package journal

import (
	"context"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/devantler-tech/business-site/server/internal/identity"
)

// Keep the same protected object prefix, registration and page inventory.
// A distinct JSON envelope also separates the authenticated keys. A reader
// from before project removal will refuse this unknown record and stay held.
func (j *Journal) projectBinding(entry identity.ProjectRemoval) (string, []byte, error) {
	u, err := url.Parse(entry.Issuer)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		len(entry.Issuer) > 500 || !nativeID.MatchString(entry.Request) || !utf8.ValidString(entry.Workspace) ||
		entry.Workspace == "" || len(entry.Workspace) > 100 || strings.TrimSpace(entry.Workspace) != entry.Workspace ||
		strings.ContainsFunc(entry.Workspace, unicode.IsControl) ||
		entry.CreatedAt.IsZero() || entry.Subject == "" || entry.Incarnation == "" {
		return "", nil, ErrUnconfirmed
	}
	entry.CreatedAt = entry.CreatedAt.UTC()
	return j.boundRecord(struct{ Project identity.ProjectRemoval }{entry})
}

// RecordProjectIntent verifies a durable record before committing a deletion.
func (j *Journal) RecordProjectIntent(ctx context.Context, entry identity.ProjectRemoval) error {
	key, data, err := j.projectBinding(entry)
	if err != nil || j.verifyRegistration(ctx) != nil {
		return ErrUnconfirmed
	}
	return j.write(ctx, key+intent, data)
}

// RecordProjectConfirmation completes only the exact original removal.
func (j *Journal) RecordProjectConfirmation(ctx context.Context, entry identity.ProjectRemoval) error {
	key, data, err := j.projectBinding(entry)
	if err != nil || j.verifyRegistration(ctx) != nil {
		return ErrUnconfirmed
	}
	found, err := j.matches(ctx, key+intent, data)
	if err != nil || !found {
		return ErrUnconfirmed
	}
	return j.write(ctx, key+confirmed, data)
}
