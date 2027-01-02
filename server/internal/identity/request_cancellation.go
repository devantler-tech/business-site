package identity

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

// errCancellationChanged refuses an agreement to a text that no longer applies.
var errCancellationChanged = errors.New("what the cancellation means has changed")

// requestCancellation is what the customer sees before they cancel a request. The
// key is the fingerprint of exactly that, and the form returns it.
type requestCancellation struct {
	Request projectRequest
	Notice  []string
	Key     string
	Refused bool // it was ordered, or the operator closed it
}

func (c requestCancellation) text() string { return strings.Join(c.Notice, "\n") }

func (s *Foundation) cancellationReady(ctx context.Context) bool {
	if !s.requestsReady(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-request-cancellation", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.requestsReady(ctx) && ctx.Err() == nil
}

// cancellationNotice says what cancelling means for a request that was not ordered:
// with no quote, with a shared quote, or with one that the customer has accepted.
func cancellationNotice(lang string, quote int, accepted bool) []string {
	if lang == "da" {
		quoted := "Forespørgslen stopper her. Vi vurderer den ikke videre og sender dig ikke et tilbud på den."
		if accepted {
			quoted = fmt.Sprintf("Din accept af tilbuddet (version %d) bortfalder. Det kan ikke længere bestilles, og du får ikke et nyt tilbud på denne forespørgsel.", quote)
		} else if quote > 0 {
			quoted = fmt.Sprintf("Tilbuddet (version %d) kan ikke længere accepteres eller bestilles, og du får ikke et nyt på denne forespørgsel.", quote)
		}
		return []string{quoted,
			"Du har ikke bestilt noget, så der er intet at betale og intet at få tilbage.",
			"Det kan ikke fortrydes. Ombestemmer du dig, kan du sende en ny forespørgsel. Pris og tidsplan vurderes så igen.",
			"Den forsvinder fra listen over dine forespørgsler. Du kan stadig læse den under annullerede forespørgsler, og den gemmes lige så længe som dine andre forespørgsler."}
	}
	quoted := "The request stops here. We will not assess it further or send you a quote for it."
	if accepted {
		quoted = fmt.Sprintf("Your acceptance of the quote (version %d) lapses. It can no longer be ordered, and you get no new quote for this request.", quote)
	} else if quote > 0 {
		quoted = fmt.Sprintf("The quote (version %d) can no longer be accepted or ordered, and you get no new one for this request.", quote)
	}
	return []string{quoted,
		"You have not ordered anything, so there is nothing to pay and nothing to get back.",
		"It can't be undone. If you change your mind, you can send a new request. Price and schedule are then assessed again.",
		"It leaves the list of your requests. You can still read it under cancelled requests, and it is kept as long as your other requests."}
}

// requestCancelled reports whether the customer cancelled the request, or the operator closed
// the project before anyone ordered it. A finished build's own closure is neither. Its callers
// hold the request lock, under which a cancellation is written too.
func requestCancelled(ctx context.Context, tx pgx.Tx, id, client string) (bool, error) {
	var cancelled bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_request_closures WHERE request_id=$1 AND client_id=$2 AND client_subject IS NOT NULL)
 OR EXISTS(SELECT 1 FROM public.portal_project_archives WHERE request_id=$1 AND client_id=$2)
  AND NOT EXISTS(SELECT 1 FROM portal_orders WHERE request_id=$1)`, id, client).Scan(&cancelled); err != nil {
		return false, errTriageStorage
	}
	return cancelled, nil
}

// inspectCancellation says what cancelling would mean now. An order, or a closure by
// the operator, ends this way out. The caller holds the request lock, under which a
// quote, an acceptance, an order and a closure are all written. The key names the last
// decision to share or withdraw a quote, so each of those asks the customer again.
func (s *Foundation) inspectCancellation(ctx context.Context, tx pgx.Tx, id, client, lang string) (requestCancellation, error) {
	var c requestCancellation
	var accepted bool
	q := &c.Request
	if err := tx.QueryRow(ctx, `SELECT q.id,`+requestCurrentHeading+`,`+requestCurrentBrief+`,q.submitted_at,c.closed_at,c.client_subject IS NOT NULL,
 EXISTS(SELECT 1 FROM portal_orders o WHERE (o.request_id,o.client_id)=(q.id,q.client_id))
 FROM portal_requests q`+requestLatestRevision+` LEFT JOIN `+requestClosures(s.deliveryReady(ctx), false)+` c
 ON (c.request_id,c.client_id)=(q.id,q.client_id) WHERE q.id=$1 AND q.client_id=$2 AND NOT `+suggestionFeature, id, client).
		Scan(&q.ID, &q.Product, &q.Title, &q.Brief, &q.Submitted, &q.Closed, &q.ByCustomer, &q.Ordered); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return requestCancellation{}, err
		}
		return requestCancellation{}, errTriageStorage
	}
	if q.Cancelled() != nil {
		return c, nil
	}
	if c.Refused = q.Ordered || q.Closed != nil; c.Refused {
		return c, nil
	}
	// The quote that the customer can see now. A newer draft of the operator's is not
	// theirs to know of, and takes nothing away from the shared one until it is shared.
	var quote, event int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(max(v.event),0),COALESCE(max(v.proposal_version) FILTER (WHERE v.action='share'),0),
 COALESCE(bool_or(v.action='share' AND EXISTS(SELECT 1 FROM portal_proposal_acceptances a
  WHERE (a.request_id,a.client_id,a.proposal_version,a.visibility_event)=(v.request_id,v.client_id,v.proposal_version,v.event))),false)
 FROM (SELECT * FROM portal_proposal_visibility WHERE request_id=$1 AND client_id=$2 ORDER BY event DESC LIMIT 1) v`, id, client).Scan(&event, &quote, &accepted); err != nil {
		return requestCancellation{}, errTriageStorage
	}
	c.Notice = cancellationNotice(lang, quote, accepted)
	c.Key = hex.EncodeToString(digest(fmt.Sprintf("%s\n%d\n%s", id, event, c.text())))
	return c, nil
}

// beginCancellation locks the request, then the customer's own current membership.
func (s *Foundation) beginCancellation(ctx context.Context, p Principal, id, lang string) (pgx.Tx, requestCancellation, workMember, error) {
	tx, client, viewer, err := s.beginClientServiceRequest(ctx, p, id, s.cancellationReady)
	if err != nil {
		return nil, requestCancellation{}, workMember{}, err
	}
	c, err := requestCancellation{}, requireWorkViewer(ctx, tx, viewer)
	if err == nil {
		c, err = s.inspectCancellation(ctx, tx, id, client, lang)
	}
	if err != nil {
		rollbackProposalWrite(ctx, tx)
		return nil, requestCancellation{}, workMember{}, err
	}
	return tx, c, viewer, nil
}

func (s *Foundation) readCancellation(ctx context.Context, p Principal, id, lang string, check workResponseCheck) (requestCancellation, error) {
	tx, c, viewer, err := s.beginCancellation(ctx, p, id, lang)
	if err != nil {
		return requestCancellation{}, err
	}
	defer rollbackProposalWrite(ctx, tx)
	return c, s.finishCancellation(ctx, p, tx, c, viewer, check)
}

// finishCancellation answers only the session it was asked by, a refusal too.
func (s *Foundation) finishCancellation(ctx context.Context, p Principal, tx pgx.Tx, c requestCancellation, viewer workMember, check workResponseCheck) error {
	err := s.finishProposalResponse(ctx, p, tx, s.cancellationReady, time.Time{}, viewer.Client, check)
	if err == nil && c.Refused {
		err = errProposalConflict
	}
	return err
}

// cancelRequest records the cancellation once, with the text the customer agreed to.
// A repeat changes nothing, whatever it carries. Any other text is refused, because
// what they agreed to is not what would happen.
func (s *Foundation) cancelRequest(ctx context.Context, p Principal, id, lang, key string, check workResponseCheck) error {
	tx, c, viewer, err := s.beginCancellation(ctx, p, id, lang)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	if c.Request.Cancelled() == nil && !c.Refused {
		if key != c.Key {
			return errCancellationChanged
		}
		if _, err := tx.Exec(ctx, `INSERT INTO portal_request_closures(request_id,client_id,client_issuer,client_subject,agreed_notice) VALUES($1,$2,$3,$4,$5)`,
			id, viewer.Client, p.issuer, p.subject, c.text()); err != nil {
			return errTriageStorage
		}
	}
	return s.finishCancellation(ctx, p, tx, c, viewer, check)
}

// parseCancellationForm admits exactly the fingerprint and the box. A missing box is
// for the customer to tick, so it isn't malformed.
func parseCancellationForm(r *http.Request) (key string, confirmed, valid bool) {
	if r.ParseForm() != nil {
		return "", false, false
	}
	for name, values := range r.PostForm {
		if len(values) != 1 {
			return "", false, false
		}
		switch name {
		case "csrf_token", "lang", "notice", "confirm":
		default:
			return "", false, false
		}
	}
	key = r.PostForm.Get("notice")
	return key, r.PostForm.Get("confirm") == "yes", len(key) == 64
}

// cancellation shows what cancelling means, and records it only from its own form.
func (b *browser) cancellation(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, p, check, ok := b.beginDecision(w, r, b.foundation.cancellationReady)
	defer cancel()
	if !ok {
		return
	}
	// Optional display evaluations may wait, so they come before every private read.
	tasks := b.clientTasks(ctx, "requests")
	tasks.Current = "location"
	id, status, problem := r.PathValue("id"), http.StatusOK, ""
	if r.Method == http.MethodPost {
		key, confirmed, valid := parseCancellationForm(r)
		if !valid {
			b.render(w, r, 400, "error", "", "")
			return
		}
		status, problem = http.StatusBadRequest, "unconfirmed"
		if confirmed {
			err := b.foundation.cancelRequest(ctx, p, id, language(r), key, check)
			if !errors.Is(err, errCancellationChanged) {
				b.cancellationResult(w, r, err)
				return
			}
			status, problem = http.StatusConflict, "changed"
		}
	}
	c, err := b.foundation.readCancellation(ctx, p, id, language(r), check)
	if err != nil || c.Request.Cancelled() != nil {
		b.cancellationResult(w, r, err)
		return
	}
	page := b.requestPage(r, "cancel", c.Request, nil, problem)
	page.ClientTasks, page.Cancellation = tasks, c
	var html bytes.Buffer
	if err := b.templates().ExecuteTemplate(&html, "requests.html", page); err != nil {
		b.triageError(w, r, errTriageStorage)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(html.Bytes())
}

// cancellationResult leads back to the request, which shows what is recorded.
func (b *browser) cancellationResult(w http.ResponseWriter, r *http.Request, err error) {
	b.decisionResult(w, r, err, func() {
		b.renderRequests(w, r, http.StatusConflict, "cancel-refused", projectRequest{ID: r.PathValue("id")}, nil, "")
	})
}
