package runtimeapp

import (
	"context"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"
)

// closingListener signals when the server has stopped accepting new visits.
type closingListener struct {
	net.Listener
	closed chan struct{}
	once   sync.Once
}

func (l *closingListener) Close() error {
	err := l.Listener.Close()
	l.once.Do(func() { close(l.closed) })
	return err
}

// TestServerRollout exercises the site's real withdrawal and shutdown deadlines.
// Use fresh connections so a cached connection cannot hide a closed listener.
func TestServerRollout(t *testing.T) {
	l := &closingListener{Listener: newServerListener(t), closed: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	started := make(chan struct{}, 2)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.WriteHeader(http.StatusOK)
			return
		case "/late", "/long":
			// Both requests arrive five seconds into withdrawal. Only
			// the shorter one can complete before the shared deadline.
			work := 3 * time.Second
			if r.URL.Path == "/long" {
				work = 8 * time.Second
			}
			started <- struct{}{}
			select {
			case <-time.After(work):
			case <-r.Context().Done():
				return
			}
		}
		_, _ = io.WriteString(w, "public page")
	})
	go func() { done <- ServeReady(ctx, l, h, func() { close(ready) }) }()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("listener did not start")
	}
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 12 * time.Second}
	visit := func(path string) string {
		res, err := client.Get("http://" + l.Addr().String() + path)
		if err != nil {
			return "disconnected"
		}
		body, readErr := io.ReadAll(res.Body)
		closeErr := res.Body.Close()
		if readErr != nil || closeErr != nil {
			return "incomplete"
		}
		if path == "/healthz" {
			return res.Status
		}
		if res.StatusCode != http.StatusOK {
			return res.Status
		}
		return string(body)
	}
	if visit("/healthz") != "200 OK" || visit("/da/") != "public page" {
		t.Fatal("server not ready before withdrawal")
	}
	start := time.Now()
	deadline := time.After(11 * time.Second)
	cancel()
	if visit("/healthz") != "503 Service Unavailable" || visit("/da/") != "public page" {
		t.Fatal("expected a failed probe and a working visitor route during withdrawal")
	}
	select {
	case <-done:
		t.Fatal("listener stopped before the gateway could withdraw it")
	case <-time.After(time.Until(start.Add(5 * time.Second))):
	}
	late, long := make(chan string, 1), make(chan string, 1)
	go func() { late <- visit("/late") }()
	go func() { long <- visit("/long") }()
	for range 2 {
		select {
		case <-started:
		case <-l.closed:
			t.Fatal("listener stopped before accepting late visitors")
		case <-deadline:
			t.Fatal("late visits did not arrive")
		}
	}
	t.Logf("late visits accepted at %v", time.Since(start))
	select {
	case <-l.closed:
		if time.Since(start) < withdrawalWindow {
			t.Fatal("listener closed before the end of withdrawal")
		}
		t.Logf("listener closed at %v", time.Since(start))
	case <-deadline:
		t.Fatal("listener did not close")
	}
	assertListenerClosed(t, l)
	select {
	case got := <-late:
		if got != "public page" {
			t.Fatalf("late visit lost after listener closure: %s", got)
		}
		t.Logf("short visit completed at %v", time.Since(start))
	case <-deadline:
		t.Fatal("late visit did not finish")
	}
	select {
	case err := <-done:
		if err == nil || err.Error() != "runtime shutdown deadline exceeded" || time.Since(start) < 10*time.Second {
			t.Fatalf("unexpected end of shutdown after %v: %v", time.Since(start), err)
		}
	case <-deadline:
		t.Fatal("withdrawal and active work exceeded the single shutdown budget")
	}
	select {
	case got := <-long:
		if got != "disconnected" {
			t.Fatalf("long request survived the deadline: %s", got)
		}
		t.Logf("long visit disconnected by %v", time.Since(start))
	case <-deadline:
		t.Fatal("long visit outlived the shared budget")
	}
}
