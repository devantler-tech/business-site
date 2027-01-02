// Command stripe-sandbox-offer-catalog plans or creates the portal's Stripe test products.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/devantler-tech/business-site/server/internal/stripe"
)

var errUsage = errors.New("usage: stripe-sandbox-offer-catalog --test-key-file FILE [--apply]")

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout, nil); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, output io.Writer, transport http.RoundTripper) error {
	keyFile, apply, err := arguments(args)
	if err != nil {
		return err
	}
	key, err := readTestKey(keyFile)
	if err != nil {
		return err
	}
	client, err := stripe.NewSandbox(key, transport)
	if err != nil {
		return errors.New("the test key file must contain one restricted Stripe test key")
	}
	actions, err := client.ReconcileSandboxOfferProducts(ctx, apply)
	if err != nil {
		// Reconciliation reports fixed diagnostics with catalogue names.
		return err
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(actions); err != nil {
		return errors.New("could not write the sandbox offer product results to stdout")
	}
	return nil
}

func arguments(args []string) (keyFile string, apply bool, err error) {
	for len(args) > 0 {
		flag, value, hasValue := strings.Cut(args[0], "=")
		args = args[1:]
		switch {
		case flag == "--apply" && !hasValue && !apply:
			apply = true
		case flag == "--test-key-file" && keyFile == "":
			if !hasValue && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
				value, args = args[0], args[1:]
			}
			if value == "" {
				return "", false, errUsage
			}
			keyFile = value
		default:
			return "", false, errUsage
		}
	}
	if keyFile == "" {
		return "", false, errUsage
	}
	return keyFile, apply, nil
}

func readTestKey(path string) (string, error) {
	const limit = 16 * 1024
	errPrivateFile := errors.New("provide a readable private regular file with --test-key-file")
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", errPrivateFile
	}
	defer func() { _ = root.Close() }()
	// Like the portal's Stripe projection, allow links confined to the input directory.
	// Nonblocking open lets the descriptor check reject pipes without waiting for a writer.
	file, err := root.OpenFile(filepath.Base(path), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", errPrivateFile
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o137 != 0 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return "", errPrivateFile
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (owner.Uid != 0 && uint64(owner.Uid) != uint64(os.Geteuid())) ||
		(info.Mode().Perm()&0o040 != 0 && uint64(owner.Gid) != uint64(os.Getegid())) {
		return "", errPrivateFile
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) > limit {
		return "", errPrivateFile
	}
	key := string(data)
	if value, found := strings.CutSuffix(key, "\n"); found {
		key = strings.TrimSuffix(value, "\r")
	}
	return key, nil
}
