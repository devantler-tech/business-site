package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestReadBearerUsesPrivateProofFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "proof")
	if err := os.WriteFile(path, []byte("synthetic-worker-proof\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if proof, err := readBearer(path); proof != "synthetic-worker-proof" || err != nil {
		t.Fatal("private proof was refused")
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readBearer(path); err == nil {
		t.Fatal("shared proof file was accepted")
	}
	external := filepath.Join(t.TempDir(), "outside-proof")
	if err := os.WriteFile(external, []byte("unrelated"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(external, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readBearer(link); err == nil {
		t.Fatal("proof outside the configured directory was accepted")
	}
}

func TestRunRejectsUnboundConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proof")
	for _, origin := range []string{
		"",
		"http://worker.example",
		"https://worker.example/not-an-origin",
		"https://worker.example/?redirect=elsewhere",
		"https://user@worker.example",
	} {
		if err := run(t.Context(), []string{"-origin", origin, "-bearer-file", path}, &mcp.StdioTransport{}); err == nil {
			t.Errorf("accepted origin %s", origin)
		}
	}
}
