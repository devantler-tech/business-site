package identity

import (
	"context"
	"encoding/json"
	"log"
	"log/slog"
	"slices"
	"sync"
	"testing"
)

type testProjectJournal struct {
	fixtureDeletionJournal
	intents, confirmed         []ProjectRemoval
	intentErr, confirmationErr error
	during                     func()
}

func (j *testProjectJournal) RecordProjectIntent(_ context.Context, entry ProjectRemoval) error {
	j.intents = append(j.intents, entry)
	if j.during != nil {
		j.during()
	}
	return j.intentErr
}

func (j *testProjectJournal) RecordProjectConfirmation(_ context.Context, entry ProjectRemoval) error {
	j.confirmed = append(j.confirmed, entry)
	return j.confirmationErr
}

type projectLogWriter struct {
	mu  sync.Mutex
	b   *browserFixture
	ids []string
}

func (w *projectLogWriter) Write(line []byte) (int, error) {
	var event map[string]string
	if err := json.Unmarshal(line, &event); err != nil || event["msg"] != "project_deleted" || event["level"] != "INFO" || event["time"] == "" || len(event) != 4 || !opaqueRequestID.MatchString(event["request_id"]) {
		w.b.t.Error("expected only the event and one opaque ID with standard log metadata")
		return len(line), nil
	}
	id := event["request_id"]
	// Another connection must already see the deletion at log time.
	var gone bool
	if err := w.b.pool.QueryRow(w.b.f.ctx, `SELECT NOT EXISTS(SELECT 1 FROM portal_requests WHERE id=$1)`, id).Scan(&gone); err != nil || !gone {
		w.b.t.Error("logged before commit", err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ids = append(w.ids, id)
	return len(line), nil
}

func captureProjectDeletions(t *testing.T, b *browserFixture) func(...string) {
	t.Helper()
	// Replacing the default logger also redirects package log, and restoring it does not undo that.
	previous, output, flags := slog.Default(), log.Writer(), log.Flags()
	w := &projectLogWriter{b: b}
	slog.SetDefault(slog.New(slog.NewJSONHandler(w, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previous)
		log.SetOutput(output)
		log.SetFlags(flags)
	})
	return func(ids ...string) {
		t.Helper()
		w.mu.Lock()
		defer w.mu.Unlock()
		want := slices.Sorted(slices.Values(ids))
		if !slices.Equal(slices.Sorted(slices.Values(w.ids)), want) {
			t.Fatalf("expected one entry for each committed project, got %d for %d", len(w.ids), len(want))
		}
	}
}
