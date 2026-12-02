package main

import (
	"context"
	"flag"
	"net"

	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
)

func runCustomerGrantGuard(ctx context.Context, options *flag.FlagSet, seen map[string]int, projection, listen string, listenTCP func(string, string) (net.Listener, error)) error {
	allowed := seen["customer-grant-guard-projection"] == 1 && seen["listen"] <= 1 && listen != ""
	options.Visit(func(option *flag.Flag) {
		if option.Name != "customer-grant-guard-projection" && option.Name != "listen" {
			allowed = false
		}
	})
	if !allowed || !validPackageIdentity() || ctx.Err() != nil {
		return runtimeapp.ErrCustomerGrantGuard
	}
	handler, err := runtimeapp.CustomerGrantGuard(projection)
	if err != nil {
		return err
	}
	listener, err := listenTCP("tcp", listen)
	if err != nil {
		return runtimeapp.ErrCustomerGrantGuard
	}
	return runtimeapp.Serve(ctx, listener, handler)
}
