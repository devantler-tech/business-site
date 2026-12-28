package main

import (
	"context"
	"io"

	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
)

const (
	oldEnquiriesOption = "old-enquiries"
	mailboxOption      = "mailbox-projection"
)

// oldEnquiries leaves the number of old enquiries in the finished job's status, like the
// weekly numbers (#1804). A failure says unknown and fails the job, never zero.
func oldEnquiries(ctx context.Context, seen map[string]int, enabled bool, migrationFile, migrationProjection, mailbox, status string, output io.Writer) error {
	// The mailbox is the only option beside the two that every migration-role command takes.
	database := map[string]int{}
	for option, count := range seen {
		if option != mailboxOption {
			database[option] = count
		}
	}
	input, projected, valid := migrationCommandInput(database, oldEnquiriesOption, migrationFile, migrationProjection)
	if !enabled || !valid || seen[mailboxOption] != 1 || !validPackageIdentity() || !clearPostgresEnvironment() {
		return runtimeapp.ErrOldEnquiries
	}
	report, failure := runtimeapp.OldEnquiries(ctx, input, projected, mailbox)
	text := "old-enquiries/v1 unknown\n"
	if failure == nil {
		text = report.String()
	}
	if leaveReport(status, text, output) != nil || failure != nil {
		return runtimeapp.ErrOldEnquiries
	}
	return nil
}
