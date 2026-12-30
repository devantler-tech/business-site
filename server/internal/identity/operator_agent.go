package identity

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/open-feature/go-sdk/openfeature"
)

// VerifyMachine verifies a non-interactive proof without creating a session.
func (b *Broker) VerifyMachine(ctx context.Context, raw string) (Principal, error) {
	if b == nil || b.verifier == nil || raw == "" || len(raw) > 16384 || ctx.Err() != nil {
		return Principal{}, ErrDenied
	}
	token, err := b.verifier.Verify(ctx, raw)
	if err != nil || token.Issuer != b.issuer || len(token.Audience) != 1 || token.Audience[0] != b.clientID || !machineSubject(token.Subject) || token.Nonce != "" {
		return Principal{}, ErrDenied
	}
	var claims struct {
		AuthorizedParty string `json:"azp"`
		NotBefore       int64  `json:"nbf"`
	}
	now := time.Now()
	if token.Claims(&claims) != nil || (claims.AuthorizedParty != "" && claims.AuthorizedParty != b.clientID) || token.IssuedAt.IsZero() || token.IssuedAt.Unix() <= 0 || token.IssuedAt.After(now.Add(30*time.Second)) || !token.Expiry.After(token.IssuedAt) || token.Expiry.Sub(token.IssuedAt) > 5*time.Minute || !now.Before(token.Expiry) || claims.NotBefore > now.Unix() || ctx.Err() != nil {
		return Principal{}, ErrDenied
	}
	return Principal{issuer: b.issuer, subject: token.Subject, audience: b.clientID, expires: token.Expiry}, nil
}

// agentActions is a closed catalogue, never a prefix or HTTP-method rule. Adding
// an operation deliberately decides whether it is standard access or needs an exact grant.
// Money movement and deletion have no grantable entry and cannot be configured.
var agentActions = map[string]bool{
	"invitations.list": false, "workspaces.list": false, "workspaces.members.list": false,
	"audit.list": false, "openapi.read": false,
	"invitations.create": true, "invitations.revoke": true, "workspaces.create": true,
	"members.deactivate": true, "members.reactivate": true,
	agentOfferDraftRead: true, agentOfferDraftSave: true,
	agentOfferFeedback:       true,
	agentProjectFeedbackRead: true,
	agentPortalView:          true,
}

type agentSubject struct {
	Issuer           string   `json:"issuer"`
	Subject          string   `json:"subject"`
	Audience         string   `json:"audience,omitempty"`
	Grants           []string `json:"grants"`
	OfferRequests    []string `json:"offer_requests,omitempty"`
	FeedbackRequests []string `json:"feedback_requests,omitempty"`
}

// UnmarshalJSON refuses duplicate properties as well as unknown ones: a policy
// must have one meaning before it is installed, regardless of JSON consumer.
func (a *agentSubject) UnmarshalJSON(raw []byte) error {
	decoder, err := newPolicyObjectDecoder(raw)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		if err != nil || !ok || seen[name] {
			return ErrDenied
		}
		seen[name] = true
		switch name {
		case "issuer":
			err = decoder.Decode(&a.Issuer)
		case "subject":
			err = decoder.Decode(&a.Subject)
		case "audience":
			err = decoder.Decode(&a.Audience)
			if a.Audience == "" {
				return ErrDenied
			}
		case "grants":
			err = decoder.Decode(&a.Grants)
		case "offer_requests":
			err = decoder.Decode(&a.OfferRequests)
		case "feedback_requests":
			err = decoder.Decode(&a.FeedbackRequests)
			if a.FeedbackRequests == nil {
				return ErrDenied
			}
		default:
			return ErrDenied
		}
		if err != nil {
			return ErrDenied
		}
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') || decoder.Decode(new(any)) != io.EOF {
		return ErrDenied
	}
	return nil
}

func newPolicyObjectDecoder(raw []byte) (*json.Decoder, error) {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return nil, ErrDenied
	}
	return decoder, nil
}

type agentAccess struct {
	issuer  string
	brokers map[string]*Broker
	*agentPolicy
}

type agentRegistration struct {
	audience string
	grants   map[string]bool
}

type agentPolicy struct {
	subjects         map[string]agentRegistration
	offerRequests    map[string]map[string]bool
	feedbackRequests map[string]map[string]bool
	// viewers hold only the page-view grant: they read redacted pages and
	// nothing from the JSON API, so no raw customer data reaches them.
	viewers map[string]bool
}

// LinkAgents installs only public policy and audience-specific verifiers. Platform administration
// provisions credentials separately; this application never reads a machine secret.
// Like LinkOperators, this is startup composition and must precede serving requests.
func (s *Foundation) LinkAgents(ctx context.Context, audience, raw string) error {
	if s == nil || s.broker == nil || s.broker.provider == nil || s.agents != nil || ctx.Err() != nil {
		return ErrDenied
	}
	policy, err := parseAgents(s.broker.issuer, s.broker.clientID, audience, raw)
	if err != nil || policy == nil {
		return ErrDenied
	}
	brokers := make(map[string]*Broker)
	for _, registration := range policy.subjects {
		registeredAudience := registration.audience
		if brokers[registeredAudience] == nil {
			brokers[registeredAudience] = &Broker{
				verifier: s.broker.provider.Verifier(&oidc.Config{ClientID: registeredAudience}),
				issuer:   s.broker.issuer,
				clientID: registeredAudience,
			}
		}
	}
	s.agents = &agentAccess{issuer: s.broker.issuer, brokers: brokers, agentPolicy: policy}
	return nil
}

// Each verifier retains the library's audience check. The policy then checks
// that the verified subject is registered for the exact audience it used.
func (a *agentAccess) verifyMachine(ctx context.Context, raw string) (Principal, error) {
	for _, broker := range a.brokers {
		if principal, err := broker.VerifyMachine(ctx, raw); err == nil {
			return principal, nil
		}
	}
	return Principal{}, ErrDenied
}

func (s *Foundation) agentAllowed(ctx context.Context, p Principal, action, request string) bool {
	if s == nil || s.agents == nil || s.flags == nil || s.flags.State() != openfeature.ReadyState || ctx.Err() != nil || p.issuer != s.agents.issuer || !time.Now().Before(p.expires) {
		return false
	}
	registration, listed := s.agents.subjects[p.subject]
	if !listed || registration.audience != p.audience {
		return false
	}
	grants := registration.grants
	if s.agents.viewers[p.subject] || action == agentPortalView {
		return s.agents.viewers[p.subject] && action == agentPortalView && grants[action]
	}
	switch action {
	case agentOfferDraftRead, agentOfferDraftSave, agentOfferFeedback:
		return grants[action] && s.agents.offerRequests[p.subject][request]
	case agentProjectFeedbackRead:
		return grants[action] && s.agents.feedbackRequests[p.subject][request]
	}
	if s.agents.offerRequests[p.subject] != nil || s.agents.feedbackRequests[p.subject] != nil {
		return action == "openapi.read"
	}
	explicit, known := agentActions[action]
	return known && (!explicit || grants[action])
}

type operatorAuthorityKey struct{}

// operatorAuthority belongs to one call, never to a session or caller-supplied
// field. The mutation callback checks it again using its own held transaction.
type operatorAuthority struct {
	principal                    Principal
	kind, action, client, target string
	current                      func(context.Context, privateResponseQuery) bool
	mutating                     bool
	support                      *supportMember
}

func humanOperatorAuthority(ctx context.Context) *operatorAuthority {
	authority, _ := ctx.Value(operatorAuthorityKey{}).(*operatorAuthority)
	if authority != nil && authority.kind == "operator" {
		return authority
	}
	return nil
}

// operatorMutationAllowed re-evaluates the SDK before checking the exact original
// authority. The supplied transaction avoids another pool acquisition while a
// mutation holds identity locks. Call immediately before any effect or commit.
func (b *browser) operatorMutationAllowed(ctx context.Context, query privateResponseQuery) bool {
	bound, ok := ctx.Value(operatorAuthorityKey{}).(*operatorAuthority)
	return ok && bound.current != nil && b.foundation.ready(ctx) && bound.current(ctx, query)
}

// setOperatorTarget records a validated server-selected identifier in this call's
// single audit row. Request fields can never set the actor, kind or action grant.
func setOperatorTarget(ctx context.Context, target string) {
	if bound, ok := ctx.Value(operatorAuthorityKey{}).(*operatorAuthority); ok {
		bound.target = operatorAuditTarget(target)
	}
}

// Provider subjects can exceed the audit column's 200-character bound.
// Keep the same exact fingerprint for recording and later lookups.
func operatorAuditTarget(target string) string {
	if len(target) > 200 {
		return "sha256:" + hex.EncodeToString(digest(target))
	}
	return target
}

// agentAuthorization refuses ambiguous headers and any browser-session input.
// A failed bearer never falls back to a signed-in human's broader authority.
func (b *browser) agentAuthorization(r *http.Request, action string) (*operatorAuthority, int) {
	raw, ok := agentBearer(r)
	if !ok || b.foundation.agents == nil || hasSessionCookie(r) {
		return nil, http.StatusUnauthorized
	}
	p, err := b.foundation.agents.verifyMachine(r.Context(), raw)
	if err != nil {
		return nil, http.StatusUnauthorized
	}
	bound := &operatorAuthority{principal: p, kind: "agent", action: action}
	request := r.PathValue("id")
	bound.current = func(ctx context.Context, _ privateResponseQuery) bool {
		return b.foundation.agentAllowed(ctx, p, action, request)
	}
	if !b.foundation.agentAllowed(r.Context(), p, action, request) {
		return bound, http.StatusForbidden
	}
	return bound, http.StatusOK
}

// ValidateAgents checks public machine policy before startup opens dependencies.
// An absent pair leaves machine access closed. Only this broker's machine
// subjects are accepted, with an audience distinct from its browser client.
func ValidateAgents(issuer, browserAudience, audience, raw string) error {
	_, err := parseAgents(issuer, browserAudience, audience, raw)
	return err
}

func parseAgents(issuer, browserAudience, audience, raw string) (*agentPolicy, error) {
	if audience == "" && raw == "" {
		return nil, nil
	}
	if issuer == "" || !validAgentAudience(audience, browserAudience) || len(raw) == 0 || len(raw) > 8192 {
		return nil, ErrDenied
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	var entries []agentSubject
	if decoder.Decode(&entries) != nil || decoder.Decode(new(any)) != io.EOF || len(entries) == 0 || len(entries) > 10 {
		return nil, ErrDenied
	}
	policy := &agentPolicy{
		subjects:      make(map[string]agentRegistration, len(entries)),
		offerRequests: map[string]map[string]bool{}, feedbackRequests: map[string]map[string]bool{},
		viewers: map[string]bool{},
	}
	for _, entry := range entries {
		_, duplicate := policy.subjects[entry.Subject]
		if entry.Issuer != issuer || !machineSubject(entry.Subject) || duplicate || len(entry.Grants) > len(agentActions) {
			return nil, ErrDenied
		}
		registeredAudience := entry.Audience
		if registeredAudience == "" {
			registeredAudience = audience
		}
		if !validAgentAudience(registeredAudience, browserAudience) {
			return nil, ErrDenied
		}
		grants := make(map[string]bool, len(entry.Grants))
		for _, action := range entry.Grants {
			if !agentActions[action] || grants[action] {
				return nil, ErrDenied
			}
			grants[action] = true
		}
		if grants[agentOfferDraftRead] || grants[agentOfferDraftSave] || grants[agentOfferFeedback] || entry.OfferRequests != nil {
			requests := scopedRequestIDs(entry.OfferRequests)
			grantCount := 1
			if grants[agentOfferDraftSave] {
				grantCount++
			}
			if grants[agentOfferFeedback] {
				grantCount++
			}
			if requests == nil || !grants[agentOfferDraftRead] || len(grants) != grantCount {
				return nil, ErrDenied
			}
			policy.offerRequests[entry.Subject] = requests
		}
		if grants[agentProjectFeedbackRead] || entry.FeedbackRequests != nil {
			requests := scopedRequestIDs(entry.FeedbackRequests)
			if requests == nil || !grants[agentProjectFeedbackRead] || len(grants) != 1 || entry.OfferRequests != nil {
				return nil, ErrDenied
			}
			policy.feedbackRequests[entry.Subject] = requests
		}
		if grants[agentPortalView] {
			// A viewer is a dedicated identity: combining the redacted page view
			// with any API read or write would hand it raw customer records.
			if len(grants) != 1 || entry.OfferRequests != nil || entry.FeedbackRequests != nil {
				return nil, ErrDenied
			}
			policy.viewers[entry.Subject] = true
		}
		policy.subjects[entry.Subject] = agentRegistration{audience: registeredAudience, grants: grants}
	}
	return policy, nil
}

func validAgentAudience(audience, browserAudience string) bool {
	return audience != "" && audience != browserAudience && len(audience) <= 256 && !strings.ContainsAny(audience, " \t\r\n")
}

func scopedRequestIDs(ids []string) map[string]bool {
	if len(ids) == 0 || len(ids) > 20 {
		return nil
	}
	requests := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !opaqueRequestID.MatchString(id) || requests[id] {
			return nil
		}
		requests[id] = true
	}
	return requests
}

// machineSubject recognizes Dex's canonical client-credentials subject: a
// non-empty client ID and no connector. Browser identities always have a connector.
func machineSubject(subject string) bool {
	if len(subject) > 512 {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(subject)
	if err != nil || len(raw) < 3 || raw[0] != 0x0a {
		return false
	}
	length, read := binary.Uvarint(raw[1:])
	if read <= 0 || length == 0 || length != uint64(len(raw)-1-read) {
		return false
	}
	client := string(raw[1+read:])
	return customeridentity.DexSubject(client, "") == subject
}
