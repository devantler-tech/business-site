package identity

// cspell:words Algs

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/devantler-tech/business-site/server/internal/websitecheck"
)

const (
	workerClaimAction          = "work.claim"
	workerMaterialsAction      = "work.materials"
	workerPictureAction        = "work.materials.picture"
	workerCurrentAction        = "work.current"
	workerRenewAction          = "work.renew"
	workerReleaseAction        = "work.release"
	workerAskAction            = "work.ask"
	workerQuestionReadAction   = "question.read"
	workerQuestionReviewAction = "question.review"
	workerTokenLifetime        = 5 * time.Minute
	reviewerReadAction         = "work.review.read"
	reviewerRecordAction       = "work.review.record"
	deliveryRecordReadAction   = "delivery.record.read"
)

type workCallerRole uint8

const (
	unknownWorkRole workCallerRole = iota
	workerRole
	reviewerRole
	deliverySignerRole
)

// All work API calls require a registered signing key. Each role has a closed
// set of actions, and the delivery signer can only read an approved record.
func isWorkerAction(action string) bool {
	return workGrantRole(action) != unknownWorkRole
}

func workGrantRole(action string) workCallerRole {
	switch action {
	case workerClaimAction, workerCurrentAction, workerRenewAction, workerReleaseAction, workerMaterialsAction, workerPictureAction, workerAskAction:
		return workerRole
	case reviewerReadAction, reviewerRecordAction, workerQuestionReadAction, workerQuestionReviewAction:
		return reviewerRole
	case deliveryRecordReadAction:
		return deliverySignerRole
	default:
		return unknownWorkRole
	}
}

// Match the queue actor's identity so registrations cannot share a lease owner.
type workerIdentity struct {
	issuer, subject string
}

type workerRegistration struct {
	audience string
	verifier *oidc.IDTokenVerifier
	grants   map[string]bool
}

type workerAccess struct {
	registrations map[workerIdentity]workerRegistration
	proof         workProofVerifier
}

type workerPolicyEntry struct {
	Issuer    string   `json:"issuer"`
	Audience  string   `json:"audience"`
	Subject   string   `json:"subject"`
	PublicKey string   `json:"public_key"`
	Grants    []string `json:"grants"`
}

func (entry *workerPolicyEntry) UnmarshalJSON(raw []byte) error {
	return decodeWorkerFields(raw, map[string]any{
		"issuer": &entry.Issuer, "audience": &entry.Audience, "subject": &entry.Subject,
		"public_key": &entry.PublicKey, "grants": &entry.Grants,
	})
}

// Require exact field names and reject missing required or repeated fields.
func decodeWorkerFields(raw []byte, fields map[string]any, optional ...string) error {
	decoder, err := newPolicyObjectDecoder(raw)
	if err != nil {
		return err
	}
	for decoder.More() {
		key, err := decoder.Token()
		name, _ := key.(string)
		field, found := fields[name]
		if err != nil || !found || decoder.Decode(field) != nil {
			return ErrDenied
		}
		delete(fields, name)
	}
	for _, name := range optional {
		delete(fields, name)
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') || len(fields) != 0 {
		return ErrDenied
	}
	return nil
}

// ValidateWorkers checks the optional public worker policy before startup opens dependencies.
func ValidateWorkers(brokerIssuer, browserAudience, raw string) error {
	return ValidateWorkerPolicy(brokerIssuer, browserAudience, raw, "")
}

// ValidateWorkerPolicy also checks the independent evidence key, if configured.
func ValidateWorkerPolicy(brokerIssuer, browserAudience, raw, proofKey string) error {
	_, err := parseWorkerPolicy(brokerIssuer, browserAudience, raw, proofKey)
	return err
}

func parseWorkers(brokerIssuer, browserAudience, raw string) (*workerAccess, error) {
	return parseWorkerPolicy(brokerIssuer, browserAudience, raw, "")
}

func parseWorkerPolicy(brokerIssuer, browserAudience, raw, proofKey string) (*workerAccess, error) {
	if proofKey != "" && (raw == "" || !validWorkDigest(proofKey)) {
		return nil, ErrDenied
	}
	if raw == "" {
		return nil, nil
	}
	if brokerIssuer == "" || browserAudience == "" || len(raw) > 16384 || !utf8.ValidString(raw) {
		return nil, ErrDenied
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	var entries []workerPolicyEntry
	if decoder.Decode(&entries) != nil || decoder.Decode(new(any)) != io.EOF || entries == nil || len(entries) > 10 {
		return nil, ErrDenied
	}
	if len(entries) == 0 && proofKey == "" {
		return nil, nil
	}
	if len(entries) == 0 {
		return nil, ErrDenied
	}
	access := &workerAccess{registrations: make(map[workerIdentity]workerRegistration, len(entries))}
	keys := make(map[string]bool, len(entries))
	roles := make(map[string]workCallerRole, len(entries))
	if proofKey != "" {
		key, err := hex.DecodeString(proofKey)
		if err != nil {
			return nil, ErrDenied
		}
		access.proof = workProofVerifier{key: key, check: websitecheck.Matches}
		keys[string(key)] = true
	}
	for _, entry := range entries {
		identity := workerIdentity{entry.Issuer, entry.Subject}
		if _, duplicate := access.registrations[identity]; duplicate || entry.Issuer == brokerIssuer || entry.Audience == browserAudience ||
			!validWorkerIdentifier(entry.Issuer, 512) || !validWorkerIdentifier(entry.Audience, 256) || !validWorkerIdentifier(entry.Subject, 512) || entry.Grants == nil {
			return nil, ErrDenied
		}
		key, err := workerPublicKey(entry.PublicKey)
		if err != nil || keys[string(key)] {
			return nil, ErrDenied
		}
		keys[string(key)] = true
		grants := make(map[string]bool, len(entry.Grants))
		role := workerRole
		if len(entry.Grants) != 0 {
			role = workGrantRole(entry.Grants[0])
		}
		// Preserve existing separation between workers and reviewers, and
		// require a unique subject for the independent signer across issuers.
		if previous, found := roles[entry.Subject]; found && (previous != role || role == deliverySignerRole) {
			return nil, ErrDenied
		}
		roles[entry.Subject] = role
		for _, action := range entry.Grants {
			if actionRole := workGrantRole(action); actionRole == unknownWorkRole || actionRole != role || grants[action] {
				return nil, ErrDenied
			}
			grants[action] = true
		}
		if grants[reviewerReadAction] != grants[reviewerRecordAction] || (grants[workerQuestionReviewAction] && !grants[workerQuestionReadAction]) {
			return nil, ErrDenied
		}
		verifier := oidc.NewVerifier(entry.Issuer, &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{key}}, &oidc.Config{
			ClientID: entry.Audience, SupportedSigningAlgs: []string{"EdDSA"},
		})
		access.registrations[identity] = workerRegistration{entry.Audience, verifier, grants}
	}
	return access, nil
}

func validWorkerIdentifier(value string, limit int) bool {
	return value != "" && len(value) <= limit && !strings.ContainsFunc(value, func(r rune) bool {
		return r == utf8.RuneError || unicode.IsControl(r) || unicode.IsSpace(r)
	})
}

func workerPublicKey(raw string) (ed25519.PublicKey, error) {
	raw = strings.TrimSpace(raw)
	// pem.Decode can skip earlier text or malformed blocks. Require one block at the start.
	firstLine, _, _ := strings.Cut(raw, "\n")
	if strings.TrimSuffix(firstLine, "\r") != "-----BEGIN PUBLIC KEY-----" || strings.Count(raw, "-----BEGIN ") != 1 {
		return nil, ErrDenied
	}
	block, rest := pem.Decode([]byte(raw))
	if block == nil || block.Type != "PUBLIC KEY" || len(block.Headers) != 0 || len(rest) != 0 {
		return nil, ErrDenied
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	key, ok := parsed.(ed25519.PublicKey)
	if err != nil || !ok {
		return nil, ErrDenied
	}
	return key, nil
}

// Only a registered work caller's static public key can admit this token.
func (access *workerAccess) verify(ctx context.Context, raw string) (Principal, error) {
	if access == nil || raw == "" || len(raw) > 16384 || ctx.Err() != nil {
		return Principal{}, ErrDenied
	}
	for identity, registration := range access.registrations {
		token, err := registration.verifier.Verify(ctx, raw)
		if err != nil || token.Issuer != identity.issuer || token.Subject != identity.subject ||
			len(token.Audience) != 1 || token.Audience[0] != registration.audience || token.Nonce != "" {
			continue
		}
		var claims struct {
			IssuedAt        int64  `json:"iat"`
			Expiry          int64  `json:"exp"`
			NotBefore       int64  `json:"nbf"`
			AuthorizedParty string `json:"azp"`
		}
		if token.Claims(&claims) != nil {
			return Principal{}, ErrDenied
		}
		issuedAt, expires := time.Unix(claims.IssuedAt, 0), time.Unix(claims.Expiry, 0)
		now := time.Now()
		if claims.IssuedAt <= 0 || issuedAt.After(now) || !now.Before(expires) || expires.Sub(issuedAt) > workerTokenLifetime ||
			claims.NotBefore > now.Unix() || (claims.AuthorizedParty != "" && claims.AuthorizedParty != registration.audience) || ctx.Err() != nil {
			return Principal{}, ErrDenied
		}
		return Principal{issuer: identity.issuer, subject: identity.subject, audience: registration.audience, expires: expires}, nil
	}
	return Principal{}, ErrDenied
}

func (access *workerAccess) allowed(ctx context.Context, p Principal, action string) bool {
	if access == nil || ctx.Err() != nil || !time.Now().Before(p.expires) || !isWorkerAction(action) {
		return false
	}
	registration, found := access.registrations[workerIdentity{p.issuer, p.subject}]
	return found && registration.audience == p.audience && registration.grants[action]
}
