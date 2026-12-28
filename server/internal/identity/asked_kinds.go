package identity

// cspell:words computeren mobilapp webshop

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	markAskedKindAction  = "requests.kind.mark"
	markAskedKindPath    = "/portal/operator/requests/{id}/asked-kind"
	countAskedKindAction = "requests.kind.count"
	countAskedKindPath   = "/portal/operator/requests/asked-kinds"
)

// askedKind is a kind of software that people ask for and we don't build yet (#1916).
type askedKind string

var askedKinds = []askedKind{"phone-app", "desktop", "shop", "other"}

// Label is empty for a request without a mark.
func (k askedKind) Label(lang string) string {
	switch k {
	case "phone-app":
		return auditLabel(lang, "Phone app", "Mobilapp")
	case "desktop":
		return auditLabel(lang, "Desktop program", "Program til computeren")
	case "shop":
		return auditLabel(lang, "Online shop", "Webshop")
	case "other":
		return auditLabel(lang, "Something else", "Noget andet")
	}
	return ""
}

// askedKindCount is a kind the operator can choose, with the questions counted this month.
type askedKindCount struct {
	Kind      askedKind
	Questions int64
}

// readAskedKinds is for a current operator only.
func (s *Foundation) readAskedKinds(ctx context.Context, p Principal) ([]askedKindCount, error) {
	if err := s.triageOperator(ctx, p); err != nil {
		return nil, err
	}
	year, month, _ := time.Now().In(copenhagen).Date()
	rows, err := s.pool.Query(ctx, `SELECT a.kind,(SELECT count(*) FROM portal_asked_kinds k
  WHERE k.kind=a.kind AND k.client_id IS NULL AND k.counted_at>=$2)
 FROM unnest($1::text[]) WITH ORDINALITY a(kind,place) ORDER BY a.place`, askedKinds, time.Date(year, month, 1, 0, 0, 0, 0, copenhagen))
	if err != nil {
		return nil, errTriageStorage
	}
	counts, err := pgx.CollectRows(rows, pgx.RowToStructByPos[askedKindCount])
	if err != nil {
		return nil, errTriageStorage
	}
	return counts, s.triageOperator(ctx, p)
}

// saveAskedKind marks a request, or counts one question from an email or the contact form.
func (b *browser) saveAskedKind(ctx context.Context, r *http.Request) (any, error) {
	var kind, key, lang string
	err := decodeOperatorInput(r, nil, map[string]*string{"kind": &kind, "key": &key, "lang": &lang})
	request := r.PathValue("id")
	valid := slices.Contains(askedKinds, askedKind(kind))
	if request == "" {
		valid = valid && opaqueRequestID.MatchString(key)
	} else {
		valid = (valid || kind == "none") && key == "" && opaqueRequestID.MatchString(request)
	}
	if err != nil || !valid {
		return nil, errOperatorInput
	}
	tx, err := b.foundation.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if request == "" {
		// Sending the same form again counts nothing.
		_, err = tx.Exec(ctx, `INSERT INTO portal_asked_kinds(id,kind) VALUES($1,$2) ON CONFLICT DO NOTHING`, key, kind)
	} else {
		err = markAskedKind(ctx, tx, request, kind)
	}
	if err != nil {
		return nil, err
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return nil, ErrDenied
	}
	return map[string]bool{"saved": true}, tx.Commit(ctx)
}

// markAskedKind replaces the mark on a request, or removes it when the kind is none.
func markAskedKind(ctx context.Context, tx pgx.Tx, request, kind string) error {
	if err := lockProposalRequest(ctx, tx, request); err != nil {
		return err
	}
	var client string
	err := tx.QueryRow(ctx, `SELECT client_id FROM portal_requests WHERE id=$1`, request).Scan(&client)
	if errors.Is(err, pgx.ErrNoRows) {
		return errOperatorInput
	}
	if err != nil {
		return err
	}
	setOperatorTarget(ctx, request)
	if _, err = tx.Exec(ctx, `DELETE FROM portal_asked_kinds WHERE (id,client_id)=($1,$2)`, request, client); err != nil || kind == "none" {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO portal_asked_kinds(id,client_id,kind) VALUES($1,$2,$3)`, request, client, kind)
	return err
}
