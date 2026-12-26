package runtimeapp

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"
)

// idleTimeout is longer than the gateway's 60 seconds. With equal limits the gateway can send a
// request on a connection the server is just closing, and the visitor gets a 503 from a healthy portal.
const idleTimeout = 2 * time.Minute

// Keep the public listener available for one readiness interval plus a second
// for routing updates. This time comes out of the existing shutdown budget.
const (
	withdrawalWindow = 6 * time.Second
	shutdownBudget   = 10 * time.Second
)

// Serve bounds request resources and drains owned work on cancellation. The HTTP
// library's panic/request diagnostics cannot disclose URLs or credentials in logs.
func Serve(ctx context.Context, listener net.Listener, handler http.Handler) error {
	return serve(ctx, listener, handler, nil, 0)
}

// ServeReady starts the HTTP accept loop before notifying its caller. A slow
// notification consumer cannot prevent the already announced server from serving.
// The callback runs once in its own goroutine. Its caller owns notification
// completion; server shutdown never waits for a blocked advisory output consumer.
// On cancellation the site fails its probe while still accepting visitor traffic.
func ServeReady(ctx context.Context, listener net.Listener, handler http.Handler, ready func()) error {
	return serve(ctx, listener, withWithdrawalProbe(ctx, handler), ready, withdrawalWindow)
}

func serve(ctx context.Context, listener net.Listener, handler http.Handler, ready func(), withdrawal time.Duration) error {
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: idleTimeout, MaxHeaderBytes: 32 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	var accepting <-chan struct{}
	if ready != nil {
		owned := &acceptingListener{Listener: listener, accepting: make(chan struct{})}
		listener, accepting = owned, owned.accepting
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	for {
		select {
		case <-accepting:
			accepting = nil
			if ctx.Err() == nil {
				go ready()
			}
		case err := <-done:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return errors.New("runtime listener failed")
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), shutdownBudget)
			defer cancel()
			// Shutdown closes the listener immediately. Allow stale routes to
			// reach it first, without starting a second deadline for active work.
			if withdrawal > 0 {
				select {
				case <-time.After(withdrawal):
				case <-shutdown.Done():
				}
			}
			if err := server.Shutdown(shutdown); err != nil {
				_ = server.Close()
				<-done
				return errors.New("runtime shutdown deadline exceeded")
			}
			<-done
			return nil
		}
	}
}

func withWithdrawalProbe(ctx context.Context, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" && (r.Method == http.MethodGet || r.Method == http.MethodHead) && ctx.Err() != nil {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type acceptingListener struct {
	net.Listener
	once      sync.Once
	accepting chan struct{}
}

func (l *acceptingListener) Accept() (net.Conn, error) {
	l.once.Do(func() { close(l.accepting) })
	return l.Listener.Accept()
}
