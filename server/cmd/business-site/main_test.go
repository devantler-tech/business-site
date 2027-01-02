package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
)

type writeFunc func([]byte) (int, error)

func (f writeFunc) Write(data []byte) (int, error) { return f(data) }

func publicArtifactDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "da"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"index.html", "da/index.html"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("public page"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// configuredPublicArtifact binds startup to real validated public bytes and restores build identity.
func configuredPublicArtifact(t *testing.T) string {
	t.Helper()
	dir := publicArtifactDir(t)
	artifact, err := loadPublic(dir)
	if err != nil {
		t.Fatal(err)
	}
	oldRevision, oldDigest, oldMode := revision, publicDigest, buildMode
	t.Cleanup(func() { revision, publicDigest, buildMode = oldRevision, oldDigest, oldMode })
	revision, publicDigest, buildMode = strings.Repeat("a", 40), artifact.Digest(), "development"
	return dir
}

// run and runWithListen run the command until ctx ends, without the wait after the stop signal.
func run(ctx context.Context, args []string, output io.Writer) error {
	return runWithListen(ctx, args, output, net.Listen)
}

func runWithListen(ctx context.Context, args []string, output io.Writer, listenTCP func(string, string) (net.Listener, error)) error {
	return runCommand(ctx, ctx, args, output, listenTCP)
}

// TestRuntimeAnswersVisitsShortlyAfterTheStopSignal covers a visit sent to a version that is being replaced.
func TestRuntimeAnswersVisitsShortlyAfterTheStopSignal(t *testing.T) {
	clearPortalEnvironment(t)
	dir := configuredPublicArtifact(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	serving, stopServing := runtimeapp.StopLater(t.Context(), ctx, time.Second)
	defer stopServing()
	done := make(chan error, 1)
	go func() {
		done <- runCommand(ctx, serving, []string{"--public", dir}, io.Discard, func(string, string) (net.Listener, error) { return listener, nil })
	}()
	visit := func(when string) {
		t.Helper()
		client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{}}
		defer client.CloseIdleConnections()
		res, err := client.Get("http://" + listener.Addr().String() + "/")
		if err != nil {
			t.Fatalf("a visit %s the stop signal got no answer: %v", when, err)
		}
		if err := res.Body.Close(); err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("a visit %s the stop signal got status %d: %v", when, res.StatusCode, err)
		}
	}
	visit("before")
	stop()
	time.Sleep(200 * time.Millisecond)
	visit("just after")
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the runtime did not stop cleanly: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the runtime did not stop after the wait")
	}
}

func TestRuntimeStartsBeforeAndAfterSettingsCleanup(t *testing.T) {
	clearPortalEnvironment(t)
	dir := configuredPublicArtifact(t)
	for _, value := range []string{"obsolete", ""} {
		t.Setenv("PORTAL_CLIENT_PREVIEW_DATABASE_URL", value)
		t.Setenv("PORTAL_CLIENT_PREVIEW_DATABASE_CA", value)
		_, cancel, done, join := startAnnouncedRuntime(t, []string{"--public", dir})
		cancel()
		join()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

// Exercise the real startup and cancellation path, including owned cleanup,
// without a production broker, database, fixed port or sleep-based readiness.
func TestPackagedPublicRuntimeStartsAndCancels(t *testing.T) {
	// Private migration configuration cannot turn ordinary web startup into DDL.
	t.Setenv("PORTAL_MIGRATION_DATABASE_FILE", "/missing/private-migration-file")
	clearPortalEnvironment(t)
	dir := configuredPublicArtifact(t)
	var listen string
	ready := make(chan struct{})
	var once sync.Once
	outputReleased := make(chan struct{})
	var releaseOnce sync.Once
	releaseOutput := func() { releaseOnce.Do(func() { close(outputReleased) }) }
	var announcements atomic.Int32
	var readiness string
	output := writeFunc(func(data []byte) (int, error) {
		announcements.Add(1)
		once.Do(func() { readiness = string(data); close(ready) })
		// A slow log consumer must not prevent an announced runtime from serving.
		<-outputReleased
		return len(data), nil
	})
	cancel, done, join := startRuntime(t, []string{"--public", dir, "--listen", "127.0.0.1:0"}, output, recordedListener(&listen))
	defer func() {
		releaseOutput()
		join()
	}()
	select {
	case <-ready:
	case <-done:
		t.Fatal("runtime stopped before public serving")
	case <-time.After(5 * time.Second):
		t.Fatal("runtime did not begin startup")
	}
	if !strings.HasPrefix(readiness, "runtime ready; listen="+listen+"; ") {
		t.Fatal("runtime readiness did not identify its owned listener")
	}
	client := &http.Client{Timeout: 10 * time.Second}
	res, err := client.Get("http://" + listen + "/")
	if err != nil {
		t.Fatalf("runtime announced readiness without serving the public page: %v", err)
	}
	body, readErr := io.ReadAll(res.Body)
	closeErr := res.Body.Close()
	if readErr != nil || closeErr != nil || res.StatusCode != http.StatusOK || string(body) != "public page" {
		t.Fatal("runtime did not serve the verified public snapshot")
	}
	releaseOutput()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal("verified public runtime did not stop cleanly")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runtime did not stop after an actual public request")
	}
	if announcements.Load() != 1 {
		t.Fatal("runtime repeated its readiness announcement")
	}
}

// cancelAndJoinRuntime bounds teardown and joins before dependent fixture cleanup.
func cancelAndJoinRuntime(cancel context.CancelFunc, stopped <-chan struct{}, timeout time.Duration) error {
	cancel()
	// A completed worker succeeds even when the timeout is already expired.
	select {
	case <-stopped:
		return nil
	default:
	}
	select {
	case <-stopped:
		return nil
	case <-time.After(timeout):
		return context.DeadlineExceeded
	}
}

// clearPortalEnvironment keeps a runtime under test public-only.
func clearPortalEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{"PORTAL_DATABASE_URL", "PORTAL_OIDC_ISSUER", "PORTAL_OIDC_CLIENT_ID", "PORTAL_CALLBACK_URL", "PORTAL_CLIENT_SECRET_FILE", "PORTAL_CLIENT_SECRET_PROJECTION_FILE"} {
		t.Setenv(name, "")
	}
}

// recordedListener opens a real listener and records its address in listen.
// The readiness channel synchronizes this address with the HTTP client, and
// the runtime retains this exact listener until serving shuts down.
func recordedListener(listen *string) func(string, string) (net.Listener, error) {
	return func(network, address string) (net.Listener, error) {
		listener, err := net.Listen(network, address)
		if err == nil {
			*listen = listener.Addr().String()
		}
		return listener, err
	}
}

// startRuntime runs the runtime in a worker. join cancels it and reports a
// worker that does not stop within five seconds.
func startRuntime(t *testing.T, args []string, output io.Writer, listenTCP func(string, string) (net.Listener, error)) (context.CancelFunc, <-chan error, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		done <- runWithListen(ctx, args, output, listenTCP)
	}()
	return cancel, done, func() {
		if err := cancelAndJoinRuntime(cancel, stopped, 5*time.Second); err != nil {
			t.Error("runtime fixture cleanup did not join its worker")
		}
	}
}

// startAnnouncedRuntime starts the runtime on a real loopback listener and waits
// for its readiness announcement. It returns that listener's address with
// startRuntime's cancellation, result and join; a failed start is joined first.
func startAnnouncedRuntime(t *testing.T, args []string) (string, context.CancelFunc, <-chan error, func()) {
	t.Helper()
	var listen string
	ready := make(chan struct{})
	var once sync.Once
	output := writeFunc(func(data []byte) (int, error) {
		once.Do(func() { close(ready) })
		return len(data), nil
	})
	cancel, done, join := startRuntime(t, args, output, recordedListener(&listen))
	select {
	case <-ready:
	case err := <-done:
		join()
		t.Fatalf("runtime stopped before serving: %v", err)
	case <-time.After(5 * time.Second):
		join()
		t.Fatal("runtime did not begin startup")
	}
	return listen, cancel, done, join
}

// Exercise the actual deferred cleanup on completed, active and stuck workers.
func TestRuntimeCancelAndJoin(t *testing.T) {
	t.Run("already stopped", func(t *testing.T) {
		stopped := make(chan struct{})
		close(stopped)
		called := false
		if err := cancelAndJoinRuntime(func() { called = true }, stopped, 0); err != nil || !called {
			t.Fatal("completed worker cleanup did not cancel and join")
		}
	})
	t.Run("active worker", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		stopped := make(chan struct{})
		var finished atomic.Bool
		go func() { <-ctx.Done(); finished.Store(true); close(stopped) }()
		if err := cancelAndJoinRuntime(cancel, stopped, 5*time.Second); err != nil || !finished.Load() {
			t.Fatal("cleanup returned before worker resources were released")
		}
	})
	t.Run("bounded timeout", func(t *testing.T) {
		called := false
		if err := cancelAndJoinRuntime(func() { called = true }, make(chan struct{}), 0); err != context.DeadlineExceeded || !called {
			t.Fatal("unfinished worker was reported joined or cancellation was missed")
		}
	})
}

// TestUnpackagedBuildCannotStartAndErrorsArePrivate refuses unbound binaries without path leaks.
func TestUnpackagedBuildCannotStartAndErrorsArePrivate(t *testing.T) {
	if err := run(context.Background(), nil, io.Discard); err == nil || strings.Contains(err.Error(), "/Users") {
		t.Fatal("unpackaged binary was runnable or error disclosed a path")
	}
	if err := run(context.Background(), []string{"--public", "/private/missing/credential", "--check-public"}, io.Discard); err == nil || strings.Contains(err.Error(), "credential") {
		t.Fatal("missing artifact did not fail generically")
	}
}

// TestCheckCommandUsesActualPublicArtifactAndRejectsTampering checks the real startup digest gate.
func TestCheckCommandUsesActualPublicArtifactAndRejectsTampering(t *testing.T) {
	dir := publicArtifactDir(t)
	var output strings.Builder
	if err := run(context.Background(), []string{"--check-public", "--public", dir}, &output); err != nil {
		t.Fatal(err)
	}
	if len(strings.TrimSpace(output.String())) != 64 {
		t.Fatal("actual public digest absent")
	}
	oldRevision, oldDigest, oldMode := revision, publicDigest, buildMode
	t.Cleanup(func() { revision, publicDigest, buildMode = oldRevision, oldDigest, oldMode })
	revision = strings.Repeat("a", 40)
	publicDigest = strings.TrimSpace(output.String())
	buildMode = "development"
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), []string{"--public", dir}, io.Discard); err == nil || err.Error() != "public artifact does not match this runtime package" {
		t.Fatal("tampered artifact accepted")
	}
}

// TestTwoHostRuntimeRedirectsAcrossHosts exercises the actual host flag wiring.
func TestTwoHostRuntimeRedirectsAcrossHosts(t *testing.T) {
	clearPortalEnvironment(t)
	dir := configuredPublicArtifact(t)
	listen, cancel, done, join := startAnnouncedRuntime(t, []string{"--public", dir, "--listen", "127.0.0.1:0", "--public-host", "devantler.tech", "--portal-host", "portal.devantler.tech"})
	defer join()
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, tc := range []struct {
		host, path, location string
		status               int
	}{
		// No portal is configured here, so the portal host's root stays closed.
		{"portal.devantler.tech", "/", "", http.StatusNotFound},
		{"portal.devantler.tech", "/portal/sign-in", "/sign-in", http.StatusMovedPermanently},
		{"portal.devantler.tech", "/da/", "https://devantler.tech/da/", http.StatusFound},
		{"devantler.tech", "/portal/", "https://portal.devantler.tech/", http.StatusFound},
	} {
		req, err := http.NewRequest(http.MethodGet, "http://"+listen+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = tc.host
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("two-host runtime did not answer %s%s: %v", tc.host, tc.path, err)
		}
		// Drain the body so the connection stays reusable and shutdown is not held open.
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		if res.StatusCode != tc.status || res.Header.Get("Location") != tc.location {
			t.Fatalf("%s%s: status=%d location=%q, want %d %q", tc.host, tc.path, res.StatusCode, res.Header.Get("Location"), tc.status, tc.location)
		}
	}
	client.CloseIdleConnections()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal("two-host runtime did not stop cleanly")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("two-host runtime did not stop")
	}
}

// TestInvalidHostArgumentsNeverListen refuses partial, duplicate or malformed hosts before serving.
func TestInvalidHostArgumentsNeverListen(t *testing.T) {
	dir := configuredPublicArtifact(t)
	listened := false
	listen := func(string, string) (net.Listener, error) {
		listened = true
		return nil, errors.New("unexpected listener")
	}
	for _, hosts := range [][]string{
		{"--public-host", "devantler.tech"},
		{"--portal-host", "portal.devantler.tech"},
		{"--public-host", "devantler.tech", "--portal-host", "devantler.tech"},
		{"--public-host", "devantler.tech", "--portal-host", "www.devantler.tech"},
		{"--public-host", "Devantler.tech", "--portal-host", "portal.devantler.tech"},
		{"--public-host", "devantler.tech:443", "--portal-host", "portal.devantler.tech"},
		{"--public-host", "devantler.tech", "--portal-host", "portal.devantler.tech", "--portal-host", "other.devantler.tech"},
		{"--public-host", "localhost", "--portal-host", "portal.devantler.tech"},
	} {
		args := append([]string{"--public", dir, "--listen", "127.0.0.1:0"}, hosts...)
		if err := runWithListen(context.Background(), args, io.Discard, listen); err == nil || err.Error() != "host arguments are invalid" {
			t.Fatalf("%v: err=%v", hosts, err)
		}
	}
	if listened {
		t.Fatal("invalid host arguments opened a listener")
	}
}

// TestCheckCommandRefusesTermsThatChangeAtASetTime covers the check the packager runs before it builds the binary.
func TestCheckCommandRefusesTermsThatChangeAtASetTime(t *testing.T) {
	dir := publicArtifactDir(t)
	company := `<address data-company-address><span>Example Road 1</span><span>1234 Exampletown</span></address>`
	for name, page := range map[string]string{
		"terms/index.html":      `<main data-legal-page="terms"><p>To: [postal address on the company information page]</p></main>`,
		"da/terms/index.html":   `<main data-legal-page="terms"><p>Til: [postadressen under virksomhedsoplysninger]</p></main>`,
		"company/index.html":    company,
		"da/company/index.html": company,
	} {
		file := filepath.Join(dir, ".scheduled", "20270101T080000Z", name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(page), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := run(context.Background(), []string{"--check-public", "--public", dir}, io.Discard); err == nil || !strings.Contains(err.Error(), "scheduled version") {
		t.Fatalf("terms that appear at a set time were accepted: %v", err)
	}
}
