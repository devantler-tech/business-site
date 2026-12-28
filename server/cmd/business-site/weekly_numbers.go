package main

import (
	"context"
	"errors"
	"io"
	"io/fs"

	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
)

const weeklyNumbersOption = "weekly-numbers"

// weeklyNumbers leaves the business totals in the finished job's status, where agents
// can read them without a sign-in or access to the database (#1835). They stay out of
// the logs. Without a job, they go to the output.
func weeklyNumbers(ctx context.Context, seen map[string]int, enabled bool, migrationFile, migrationProjection, status string, output io.Writer) error {
	input, projected, valid := migrationCommandInput(seen, weeklyNumbersOption, migrationFile, migrationProjection)
	if !enabled || !valid || !validPackageIdentity() || !clearPostgresEnvironment() {
		return runtimeapp.ErrWeeklyNumbers
	}
	report, failure := runtimeapp.WeeklyNumbers(ctx, input, projected)
	text := "weekly-numbers/v1 unknown\n"
	if failure == nil {
		text = report.String()
	}
	// Some numbers are better than none, but the job must not look finished.
	if leaveReport(status, text, output) != nil || failure != nil || !report.Complete() {
		return runtimeapp.ErrWeeklyNumbers
	}
	return nil
}

// leaveReport writes a report to the job's status, or to the output when there is no job.
func leaveReport(status, text string, output io.Writer) error {
	err := writeJobStatus(status, text)
	if errors.Is(err, fs.ErrNotExist) {
		_, err = io.WriteString(output, text)
	}
	return err
}
