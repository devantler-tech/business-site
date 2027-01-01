package identity

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// StatusPath is the portal's public status page on its own host.
const StatusPath = "/statusz"

const (
	// statusLimit bounds one check, including the wait for a free connection.
	statusLimit = 2 * time.Second
	// statusKept is how long an answer is reused before the database is asked again.
	statusKept = 30 * time.Second

	statusOK    = "ok"
	statusNotOK = "not ok"
)

// overdueOrderMail reports whether a legally required order email has waited
// between 5 minutes and 24 hours. The order page shows an older one. The three
// sources are the ones sendOrderMail reads.
const overdueOrderMail = `SELECT EXISTS (SELECT 1 FROM (
 SELECT o.queued_at FROM portal_mail_outbox o
 WHERE o.kind IN ('order-confirmation','withdrawal-receipt') AND NOT EXISTS (SELECT 1 FROM portal_mail_deliveries d WHERE d.outbox_id=o.id)
 UNION ALL
 SELECT p.accepted_at FROM portal_pace_agreements p
 WHERE NOT EXISTS (SELECT 1 FROM portal_pace_mail_deliveries d WHERE d.change_id=p.id AND d.kind='confirmation')
 UNION ALL
 SELECT w.withdrawn_at FROM portal_pace_withdrawals w
 WHERE NOT EXISTS (SELECT 1 FROM portal_pace_mail_deliveries d WHERE d.change_id=w.change_id AND d.kind='withdrawal')
 ) waiting WHERE queued_at<statement_timestamp()-interval '5 minutes' AND queued_at>statement_timestamp()-interval '24 hours')`

// overdueCustomerMail names another email a customer waits for that keeps
// failing: a paid invoice, an offer or news about a project that was refused and has waited between
// 5 minutes and 24 hours, or an invitation given up within the last 24 hours. An
// email that was never tried is left out, because its feature may be switched off.
const overdueCustomerMail = `SELECT kind,last_failure,retry_due FROM (
 SELECT 'invoice' AS kind,c.settled_at AS queued_at,i.last_failure,i.retry_at<=statement_timestamp() AS retry_due
 FROM portal_invoice_mails i JOIN portal_order_charges c ON c.order_id=i.order_id AND c.period=i.period
 WHERE i.state='queued' AND i.failed_attempts>0
 UNION ALL
 SELECT 'offer',q.queued_at,'',false FROM portal_offer_mails q WHERE q.state='queued' AND q.failed_attempts>0
 UNION ALL
 SELECT 'project',q.queued_at,'',false FROM portal_progress_mails q WHERE q.state='queued' AND q.failed_attempts>0
 UNION ALL
 SELECT 'code',q.queued_at,'',false FROM portal_code_mails q WHERE q.state='queued' AND q.failed_attempts>0
 ) waiting WHERE queued_at<statement_timestamp()-interval '5 minutes' AND queued_at>statement_timestamp()-interval '24 hours'
 UNION ALL SELECT 'invitation','',false ` + pendingWorkspaceInvitationMail + `
 AND NOT n.submission_unconfirmed AND n.attempt_count>=3 + n.operator_retry::int
 AND n.last_attempt_at>statement_timestamp()-interval '24 hours'
 ORDER BY kind,last_failure DESC,retry_due DESC LIMIT 1`

// statusPage tells an outside check whether the portal works for customers. It
// reads nothing from the request. Of a fault it names the part alone, in
// customerFault's fixed words, which say nothing about a customer.
type statusPage struct {
	// fault returns "" or the part that fails, as a fixed word for the log and the page.
	fault func(context.Context) string

	mu       sync.Mutex
	checking bool
	kept     string
	checked  time.Time
}

// StatusPage answers StatusPath and passes every other request to next.
func (s *Foundation) StatusPage(next http.Handler) http.Handler {
	page := &statusPage{fault: s.customerFault}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != StatusPath {
			next.ServeHTTP(w, r)
			return
		}
		page.ServeHTTP(w, r)
	})
}

func (s *Foundation) customerFault(ctx context.Context) string {
	var overdue bool
	if err := s.pool.QueryRow(ctx, overdueOrderMail).Scan(&overdue); err != nil {
		return "database"
	}
	if overdue {
		return "order-mail"
	}
	var kind, lastFailure string
	var retryDue bool
	err := s.pool.QueryRow(ctx, overdueCustomerMail).Scan(&kind, &lastFailure, &retryDue)
	if errors.Is(err, pgx.ErrNoRows) {
		return ""
	}
	if err != nil {
		return "database"
	}
	if kind == "invoice" {
		why := invoicePublicFailure(lastFailure)
		if why == "" {
			why = "retry scheduled"
			if retryDue {
				why = "retry due"
			}
		}
		kind += ": " + why
	}
	return "customer-mail " + kind
}

// answer asks the database when the kept answer is too old. Only one visitor asks at
// a time; the others get the kept answer, which is statusNotOK until the first check
// has finished. A visitor who leaves does not cut the check short.
func (p *statusPage) answer() string {
	p.mu.Lock()
	if p.checking || !p.checked.IsZero() && time.Since(p.checked) < statusKept {
		defer p.mu.Unlock()
		if p.checked.IsZero() {
			return statusNotOK
		}
		return p.kept
	}
	p.checking = true
	p.mu.Unlock()

	answer := statusNotOK
	// Deferred, so a check that panics counts as not ok and never as still running.
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.checking, p.kept, p.checked = false, answer, time.Now()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), statusLimit)
	defer cancel()
	if fault := p.fault(ctx); fault != "" {
		log.Printf("portal: status: %s", fault)
		answer += ": " + fault
	} else {
		answer = statusOK
	}
	return answer
}

func (p *statusPage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	status, body := http.StatusServiceUnavailable, p.answer()
	if body == statusOK {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	if r.Method == http.MethodGet {
		_, _ = io.WriteString(w, body)
	}
}
