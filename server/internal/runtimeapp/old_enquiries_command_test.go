// cspell:words Forespørgsel jmap
package runtimeapp

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// oldEnquiryMailbox serves one enquiry from 2020 to the signed-in reader.
func oldEnquiryMailbox(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, password, _ := r.BasicAuth(); name != "reader" || password != "fixture-only" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/jmap/session" {
			_, _ = w.Write([]byte(`{"primaryAccounts":{"urn:ietf:params:jmap:mail":"a1"}}`))
			return
		}
		var request struct {
			Calls [][]json.RawMessage `json:"methodCalls"`
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(request.Calls) == 1 {
			_, _ = w.Write([]byte(`{"methodResponses":[["Mailbox/get",{"list":[{"id":"in","role":"inbox"}]},"folders"]]}`))
			return
		}
		_, _ = w.Write([]byte(`{"methodResponses":[["Email/query",{"queryState":"s","ids":["m"],"total":1},"query"],["Email/get",{"list":[
{"id":"m","threadId":"t","mailboxIds":{"in":true},"receivedAt":"2020-01-15T12:00:00Z","from":[{"email":"visitor@example.invalid"}],
"to":[{"email":"us@example.com"}],"subject":"Forespørgsel om webapp til fast pris"}]},"messages"]]}`))
	}))
	t.Cleanup(server.Close)
	return server
}

// TestActualExecutableOldEnquiries counts with the actual command: the mailbox over HTTPS and
// the customers as the migration role. Whatever goes wrong, the count is unknown and never zero.
func TestActualExecutableOldEnquiries(t *testing.T) {
	file, _, _ := migrationCommandFixture(t)
	binary := buildMigrationCommand(t)
	mailbox := oldEnquiryMailbox(t)
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	signIn := func(name, password string) string {
		return write(name, `{"origin":"`+mailbox.URL+`","address":"us@example.com","username":"reader","password":"`+password+`"}`)
	}
	// The command trusts the fixture's certificate like any other public one.
	t.Setenv("SSL_CERT_FILE", write("ca.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: mailbox.Certificate().Raw}))))
	good := signIn("mailbox", "fixture-only")
	const failure = "counting old enquiries failed\n"
	const unknown = "old-enquiries/v1 unknown\n" + failure
	command := func(mailbox string) []string {
		return []string{"--old-enquiries", "--migration-database-file", file, "--mailbox-projection", mailbox}
	}
	if output, err := runMigrationCommand(t, binary, command(good)...); err == nil || output != unknown {
		t.Fatalf("a portal without its tables did not stay unknown: %q, %v", output, err)
	}
	if output, err := runMigrationCommand(t, binary, "--migrate", "--migration-database-file", file); err != nil || output != "portal schema migration completed\n" {
		t.Fatal("fixture migration failed")
	}
	for _, args := range [][]string{
		{"--old-enquiries"},
		{"--old-enquiries", "--migration-database-file", file},
		{"--mailbox-projection", good, "--migration-database-file", file},
		append(command(good), "--mailbox-projection", good),
		append(command(good), "--migrate"),
	} {
		if output, err := runMigrationCommand(t, binary, args...); err == nil || output != failure {
			t.Errorf("%v was admitted: %q", args, output)
		}
	}
	for name, path := range map[string]string{
		"a relative path": "mailbox", "a missing file": filepath.Join(dir, "missing"),
		"an unknown key": write("unknown-key", `{"origin":"`+mailbox.URL+`","token":"x"}`), "a wrong password": signIn("wrong", "wrong"),
	} {
		if output, err := runMigrationCommand(t, binary, command(path)...); err == nil || output != unknown {
			t.Errorf("%s did not stay unknown: %q", name, output)
		}
	}
	output, err := runMigrationCommand(t, binary, command(good)...)
	if err != nil || !strings.HasPrefix(output, "old-enquiries/v1 checked=") || !strings.HasSuffix(output, "\nold 1\nunsure 0\nold-last-contact 2020-01-15\n") {
		t.Fatalf("one old enquiry was not counted: %q, %v", output, err)
	}
}
