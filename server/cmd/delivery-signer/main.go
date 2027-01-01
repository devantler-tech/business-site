// Command delivery-signer signs that a customer's change is live, from GitHub's
// records and the live page. Run it in a protected release context only, away
// from code that belongs to the change.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/devantler-tech/business-site/server/internal/delivery"
	"github.com/devantler-tech/business-site/server/internal/websitecheck"
)

const recordLimit = 256 << 10

func main() { os.Exit(start()) }

func start() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stdout); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// run reads the approved record from standard input and prints the receipt.
// With "public-key" it prints the key that the portal needs instead.
func run(ctx context.Context, args []string, getenv func(string) string, input io.Reader, output io.Writer) error {
	seed, err := hex.DecodeString(getenv("DELIVERY_SIGNING_KEY"))
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("DELIVERY_SIGNING_KEY needs an Ed25519 seed as 64 hex digits")
	}
	key := ed25519.NewKeyFromSeed(seed)
	if len(args) == 1 && args[0] == "public-key" {
		_, err = fmt.Fprintf(output, "%x\n", key.Public())
		return err
	}
	if len(args) != 0 {
		return errors.New("usage: delivery-signer [public-key]")
	}
	var record delivery.Record
	decoder := json.NewDecoder(io.LimitReader(input, recordLimit))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&record) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return delivery.Order
	}
	signer := delivery.Signer{
		Key: key,
		GitHub: delivery.GitHub{
			Client: &http.Client{Timeout: 20 * time.Second}, Address: "https://api.github.com", Token: getenv("GITHUB_TOKEN"),
		},
		Page: websitecheck.Page,
	}
	receipt, err := signer.Sign(ctx, &record)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, receipt)
	return err
}
