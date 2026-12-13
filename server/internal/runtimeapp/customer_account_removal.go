package runtimeapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/devantler-tech/business-site/server/internal/journal"
	"github.com/devantler-tech/business-site/server/internal/zitadel"
)

type customerRemovalConfig struct{ guard, writer, journal string }

func readCustomerRemovalConfig(getenv func(string) string, directory customerDirectoryConfig, profile string) (customerRemovalConfig, error) {
	c := customerRemovalConfig{
		guard:   getenv("PORTAL_ACCOUNT_REMOVAL_GUARD_PROJECTION_FILE"),
		writer:  getenv("PORTAL_ACCOUNT_REMOVAL_WRITER_PROJECTION_FILE"),
		journal: getenv("PORTAL_ACCOUNT_REMOVAL_JOURNAL_PROJECTION_FILE"),
	}
	if c == (customerRemovalConfig{}) {
		return c, nil
	}
	if profile != "production" || directory == (customerDirectoryConfig{}) {
		return customerRemovalConfig{}, ErrConfig
	}
	seen := map[string]bool{filepath.Clean(directory.tokenFile): true}
	for _, path := range []string{c.guard, c.writer, c.journal} {
		clean := filepath.Clean(path)
		if !filepath.IsAbs(path) || seen[clean] {
			return customerRemovalConfig{}, ErrConfig
		}
		seen[clean] = true
	}
	return c, nil
}

func linkCustomerRemoval(foundation *identity.Foundation, directory customerDirectoryConfig, c customerRemovalConfig) error {
	if c == (customerRemovalConfig{}) {
		return nil
	}
	remover, err := readCustomerRemovalWriter(directory, c, nil)
	if err != nil {
		return err
	}
	store, err := readCustomerRemovalJournal(c.journal, "", "")
	if err != nil || foundation.LinkCustomerAccountDeletion(remover, store) != nil {
		return ErrConfig
	}
	return nil
}

func readCustomerRemovalWriter(directory customerDirectoryConfig, c customerRemovalConfig, client *http.Client) (*zitadel.AccountRemover, error) {
	var inputs struct {
		ControlID string `json:"controlId"`
		Token     string `json:"token"`
	}
	if !readPrivateJSONProjection(c.writer, &inputs) || !validRemovalCredential(inputs.Token) {
		return nil, ErrConfig
	}
	if client == nil {
		client = customerProviderHTTPClient(nil)
	}
	writer, err := zitadel.New(directory.url, directory.org, func() (string, error) {
		return inputs.Token, nil
	}, client)
	if err != nil {
		return nil, ErrConfig
	}
	guard, registration, err := readCustomerGrantGuard(c.guard, client)
	if err != nil {
		return nil, ErrConfig
	}
	remover, err := zitadel.NewAccountRemover(guard, writer, registration.TargetID, registration.Endpoint, inputs.ControlID)
	if err != nil {
		return nil, ErrConfig
	}
	return remover, nil
}

type customerRemovalJournalProjection struct {
	Account     string `json:"account"`
	Bucket      string `json:"bucket"`
	Namespace   string `json:"namespace"`
	Access      string `json:"accessKeyId"`
	Secret      string `json:"secretAccessKey"`
	IndexKey    string `json:"indexKey"`
	EnvelopeKey string `json:"envelopeKey"`
}

type restoredRemovalJournalProjection struct {
	customerRemovalJournalProjection
	SessionToken string    `json:"sessionToken,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt,omitzero"`
}

func readCustomerRemovalJournal(filename, expectedScope, restoreNamespace string) (*journal.Journal, error) {
	var inputs restoredRemovalJournalProjection
	projection := any(&inputs)
	if restoreNamespace == "" {
		projection = &inputs.customerRemovalJournalProjection
	}
	if !readPrivateJSONProjection(filename, projection) {
		return nil, ErrConfig
	}
	return inputs.open(expectedScope, restoreNamespace)
}

func (inputs customerRemovalJournalProjection) scope() string {
	scope := sha256.Sum256([]byte(inputs.Account + "/" + inputs.Bucket + "/" + inputs.Namespace))
	return hex.EncodeToString(scope[:])
}

func (inputs restoredRemovalJournalProjection) open(expectedScope, restoreNamespace string) (*journal.Journal, error) {
	if (expectedScope != "" && inputs.scope() != expectedScope) || (restoreNamespace != "" && expectedScope == "") {
		return nil, ErrConfig
	}
	auth, err := inputs.credentials(restoreNamespace, time.Now())
	if err != nil {
		return nil, err
	}
	var index, envelope [32]byte
	if !decodeRemovalKey(index[:], inputs.IndexKey) || !decodeRemovalKey(envelope[:], inputs.EnvelopeKey) {
		return nil, ErrConfig
	}
	credentials := aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		if auth.CanExpire && !auth.Expires.After(time.Now()) {
			return aws.Credentials{}, ErrConfig
		}
		return auth, nil
	})
	store, err := journal.NewR2(inputs.Account, inputs.Bucket, inputs.Namespace, index, envelope, credentials)
	if err != nil {
		return nil, ErrConfig
	}
	return store, nil
}

func (inputs restoredRemovalJournalProjection) credentials(restoreNamespace string, now time.Time) (aws.Credentials, error) {
	temporary := inputs.SessionToken != "" || !inputs.ExpiresAt.IsZero()
	if !validRemovalCredential(inputs.Access) || !validRemovalCredential(inputs.Secret) {
		return aws.Credentials{}, ErrConfig
	}
	// The web runtime and registration command use the existing projection.
	// Temporary sessions are confined to the named restore.
	if temporary && (restoreNamespace == "" || inputs.Namespace != restoreNamespace ||
		len(inputs.SessionToken) > 8192 || !validRemovalCredential(inputs.SessionToken) ||
		!inputs.ExpiresAt.After(now) || inputs.ExpiresAt.After(now.Add(time.Hour))) {
		return aws.Credentials{}, ErrConfig
	}
	return aws.Credentials{
		AccessKeyID: inputs.Access, SecretAccessKey: inputs.Secret, SessionToken: inputs.SessionToken,
		CanExpire: temporary, Expires: inputs.ExpiresAt,
	}, nil
}

// RegisterCustomerRemovalJournal writes and verifies the journal's registration.
// Only the separate one-shot provisioning command calls it.
func RegisterCustomerRemovalJournal(ctx context.Context, filename string) error {
	store, err := readCustomerRemovalJournal(filename, "", "")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := store.Register(ctx); err != nil {
		return ErrConfig
	}
	return nil
}

func validRemovalCredential(value string) bool {
	return value != "" && strings.IndexFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) < 0
}

func decodeRemovalKey(key []byte, value string) bool {
	if len(value) != hex.EncodedLen(len(key)) {
		return false
	}
	_, err := hex.Decode(key, []byte(value))
	return err == nil
}
