package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/delivery"
)

func environment(key string) func(string) string {
	return func(name string) string {
		if name == "DELIVERY_SIGNING_KEY" {
			return key
		}
		return ""
	}
}

func TestPrintsOnlyThePublicKey(t *testing.T) {
	seed := strings.Repeat("0", 64)
	var output bytes.Buffer
	if err := run(t.Context(), []string{"public-key"}, environment(seed), strings.NewReader(""), &output); err != nil {
		t.Fatal(err)
	}
	// RFC 8032 key derivation of the all-zero seed.
	if got := strings.TrimSpace(output.String()); got != "3b6a27bcceb6a42d62a3a8d02a6f0d73653215771de243a63ac048a18b59da29" {
		t.Errorf("unexpected public key %s", got)
	}
}

func TestRefusesWhatItCantRead(t *testing.T) {
	key := strings.Repeat("1", 64)
	for _, tc := range []struct{ name, input string }{
		{"nothing", ""},
		{"a result it was told", `{"checksPassed":"1111111111111111111111111111111111111111"}`},
		{"two records", `{}{}`},
		{"an empty record", `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			err := run(t.Context(), nil, environment(key), strings.NewReader(tc.input), &output)
			if !errors.Is(err, delivery.Order) || output.Len() != 0 {
				t.Errorf("got %v and %q", err, output.String())
			}
		})
	}
	for _, bad := range []string{"", "11", strings.Repeat("x", 64)} {
		var output bytes.Buffer
		err := run(t.Context(), []string{"public-key"}, environment(bad), strings.NewReader(""), &output)
		if err == nil || output.Len() != 0 || bad != "" && strings.Contains(err.Error(), bad) {
			t.Error("a malformed key was used or shown")
		}
	}
	if run(t.Context(), []string{"-key", key}, environment(key), strings.NewReader(""), new(bytes.Buffer)) == nil {
		t.Error("accepted an unknown option")
	}
}
