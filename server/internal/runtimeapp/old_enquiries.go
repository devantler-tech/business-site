package runtimeapp

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"github.com/devantler-tech/business-site/server/internal/enquiries"
	"github.com/devantler-tech/business-site/server/internal/identity"
)

// ErrOldEnquiries is the entire public diagnostic of the monthly count of old enquiries.
var ErrOldEnquiries = errors.New("counting old enquiries failed")

// OldEnquiries counts the enquiries in the business mailbox that should be deleted. It asks the
// portal's database who is a customer, as the migration role, and reads the mailbox with the
// sign-in from its own confined projection. It changes neither.
func OldEnquiries(ctx context.Context, filename string, projected bool, mailboxFile string) (enquiries.Report, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	var mailbox enquiries.Mailbox
	if ctx.Err() != nil || !filepath.IsAbs(filename) || !readPrivateJSONProjection(mailboxFile, &mailbox) {
		return enquiries.Report{}, ErrOldEnquiries
	}
	pool, _, err := openMigrationPool(ctx, filename, projected, "business-site-old-enquiries")
	if err != nil {
		return enquiries.Report{}, ErrOldEnquiries
	}
	defer pool.Close()
	if !migrationRoleAllowed(ctx, pool, false) {
		return enquiries.Report{}, ErrOldEnquiries
	}
	known, err := identity.KnownPeople(ctx, pool)
	if err != nil {
		return enquiries.Report{}, ErrOldEnquiries
	}
	report, err := enquiries.Count(ctx, &http.Client{Timeout: 30 * time.Second}, mailbox, known, time.Now())
	if err != nil {
		return enquiries.Report{}, ErrOldEnquiries
	}
	return report, nil
}
