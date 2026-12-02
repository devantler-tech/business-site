package main

import (
	"context"
	"fmt"
	"io"

	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
)

func registerCustomerRemovalJournal(ctx context.Context, seen map[string]int, projection string, output io.Writer) error {
	if seen["register-customer-removal-journal-projection"] != 1 || len(seen) != 1 || !validPackageIdentity() || ctx.Err() != nil {
		return runtimeapp.ErrConfig
	}
	if err := runtimeapp.RegisterCustomerRemovalJournal(ctx, projection); err != nil {
		return err
	}
	_, err := fmt.Fprintln(output, "customer removal journal registration verified")
	return err
}
