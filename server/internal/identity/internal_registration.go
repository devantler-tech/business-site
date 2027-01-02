package identity

import (
	"context"
	"encoding/base32"
	"errors"
	"log"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

// internalApplication is an application that Devantler Tech runs for itself. The portal
// registers it in the company workspace, so nobody has to click through an order. Its
// repository says so in a file, and removing it there leaves its order as it is.
type internalApplication struct {
	Key         string // stays the same for as long as the application is registered
	Title       string // as the portal shows it
	Product     string
	Address     string
	Repository  string
	Pace        string // a monthly add-on, or empty
	Suggestions applicationSuggestions
}

// submissionKey names one step of the registration, so a repeated run finds the same record.
func (a internalApplication) submissionKey(step string) string {
	return base32.StdEncoding.EncodeToString(digest("internal-application/" + a.Key + "/" + step))[:26]
}

// internalApplicationBrief begins the brief of every application that the portal registered.
const internalApplicationBrief = "Registered automatically by the portal, because Devantler Tech runs this application for itself."

func (a internalApplication) brief() string {
	return internalApplicationBrief + "\n\n" + a.Address
}

// internalRegistrationLock lets one server at a time register.
const internalRegistrationLock = 1869820539

var errRegistrationWaits = errors.New("the internal registration has to wait")

func (s *Foundation) internalRegistrationReady(ctx context.Context) bool {
	enabled, err := s.flags.BooleanValue(ctx, "portal-internal-registration", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.internalOrderingReady(ctx) && s.operatorProjectProgressReady(ctx) &&
		s.pool.Stat().MaxConns() >= 2
}

// registrationStillOn is the last check of every write that the registration makes, inside
// that write's transaction. Turning the registration off so also stops one that has begun.
func (s *Foundation) registrationStillOn(ctx context.Context, _ pgx.Tx, _ string) error {
	if !s.internalRegistrationReady(ctx) {
		return errRegistrationWaits
	}
	return nil
}

// RunInternalRegistration reads the applications from their repositories and registers what is
// new, again and again. It needs an operator who has signed in, so a new portal waits for that.
func (s *Foundation) RunInternalRegistration(ctx context.Context, every time.Duration) {
	if s.applicationFiles == nil {
		return
	}
	var logged []applicationMistake
	for {
		if s.internalRegistrationReady(ctx) {
			applications, mistakes := readSuggestionFiles(ctx, s.applicationFiles, s.applicationChoices(ctx))
			if ctx.Err() != nil {
				return
			}
			s.applicationReading.Store(newApplicationReading(applications, mistakes))
			err := s.registerInternalApplications(ctx, applications)
			if ctx.Err() != nil {
				return
			}
			// A mistake stays until someone changes the file, so it is logged once.
			if len(mistakes) > 0 && !slices.Equal(mistakes, logged) {
				log.Printf("portal: some applications can't be registered: %q", mistakes)
			}
			logged = mistakes
			if err != nil && !errors.Is(err, errRegistrationWaits) {
				log.Print("portal: an internal application is not registered yet")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func (s *Foundation) registerInternalApplications(ctx context.Context, applications []internalApplication) error {
	if !s.internalRegistrationReady(ctx) {
		return errRegistrationWaits
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	// Like a request in the company workspace, this holds one transaction around others.
	if !s.companyTransactions.TryLock() {
		return errRegistrationWaits
	}
	defer s.companyTransactions.Unlock()
	guard, err := s.pool.Begin(ctx)
	if err != nil {
		return errTriageStorage
	}
	defer rollbackProposalWrite(ctx, guard)
	var first bool
	if err := guard.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)`, internalRegistrationLock).Scan(&first); err != nil {
		return errTriageStorage
	}
	if !first {
		return errRegistrationWaits
	}
	operator, client, err := s.internalRegistrationActors(ctx)
	if err != nil {
		return err
	}
	// Held until every step is done, so a revoked operator can't order or accept anything.
	if err := s.lockCompanyOperator(ctx, guard, operator); err != nil {
		return err
	}
	var result error
	for _, application := range applications {
		if err := s.registerInternalApplication(ctx, operator, client, application); err != nil {
			result = errors.Join(result, err)
		} else {
			result = errors.Join(result, s.applyApplicationChoices(ctx, operator, client, application))
		}
	}
	return result
}

// internalRegistrationActors gives the operator and the operator's own customer in the
// company workspace. Both must be current members, as when the operator orders by hand.
func (s *Foundation) internalRegistrationActors(ctx context.Context) (operator, client Principal, err error) {
	operator = Principal{issuer: s.broker.issuer, audience: s.broker.clientID, expires: time.Now().Add(time.Minute)}
	client = operator
	subjects := make([]string, 0, len(s.operators))
	for subject := range s.operators {
		subjects = append(subjects, subject)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return operator, client, errTriageStorage
	}
	defer rollbackProposalWrite(ctx, tx)
	// The approval of the company workspace is the approval of its internal orders.
	err = tx.QueryRow(ctx, `SELECT m.subject,m.incarnation::text FROM portal_memberships m
 JOIN portal_internal_funding_workspaces f ON f.workspace_id=m.client_id
 WHERE m.issuer=$1 AND m.client_id=$2 AND m.role='operator' AND NOT m.revoked AND m.subject=ANY($3)
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings w WHERE w.workspace_id=m.client_id AND w.closed_at IS NOT NULL)
 ORDER BY m.subject COLLATE "C" LIMIT 1`, operator.issuer, operatorWorkspace, subjects).Scan(&operator.subject, &operator.membershipIncarnation)
	if errors.Is(err, pgx.ErrNoRows) {
		return operator, client, errRegistrationWaits
	}
	if err != nil {
		return operator, client, errTriageStorage
	}
	if err = s.lockCompanyOperator(ctx, tx, operator); err != nil {
		return operator, client, err
	}
	client.subject = companyClientSubject(operator.subject)
	if client.membershipIncarnation, err = companyClientMembership(ctx, tx, operator); err != nil {
		return operator, client, err
	}
	if err = tx.Commit(ctx); err != nil {
		return operator, client, errTriageStorage
	}
	return operator, client, nil
}

// internalRegistration is how far one application has come.
type internalRegistration struct {
	Request, Order, Acceptance, Repository string
	Closed, TakenOver, Changed             bool // Changed: a person made, shared or withdrew an offer.
	Proposal, Event                        int
}

func (s *Foundation) readInternalRegistration(ctx context.Context, application internalApplication) (internalRegistration, error) {
	var r internalRegistration
	err := s.pool.QueryRow(ctx, `SELECT q.id,coalesce(o.id,''),coalesce(a.id,''),
 coalesce((SELECT t.repository FROM portal_work_targets t WHERE (t.request_id,t.client_id)=(q.id,q.client_id) ORDER BY t.seq DESC LIMIT 1),''),
 EXISTS(SELECT 1 FROM portal_request_closures c WHERE (c.request_id,c.client_id)=(q.id,q.client_id))
  OR EXISTS(SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id),
 EXISTS(SELECT 1 FROM portal_project_handoffs h WHERE (h.request_id,h.client_id)=(q.id,q.client_id)),
 coalesce((SELECT max(p.version) FROM portal_proposals p WHERE (p.request_id,p.client_id)=(q.id,q.client_id)),0),
 coalesce(v.event,0),
 EXISTS(SELECT 1 FROM portal_proposals p WHERE (p.request_id,p.client_id)=(q.id,q.client_id) AND p.submission_key<>$3)
  OR EXISTS(SELECT 1 FROM portal_proposal_visibility s WHERE (s.request_id,s.client_id)=(q.id,q.client_id) AND s.submission_key<>$4)
 FROM portal_requests q
 LEFT JOIN portal_orders o ON (o.request_id,o.client_id)=(q.id,q.client_id)
 LEFT JOIN LATERAL (SELECT event,proposal_version FROM portal_proposal_visibility
  WHERE (request_id,client_id)=(q.id,q.client_id) ORDER BY event DESC LIMIT 1) v ON true
 LEFT JOIN portal_proposal_acceptances a ON (a.request_id,a.client_id,a.proposal_version,a.visibility_event)=(q.id,q.client_id,v.proposal_version,v.event)
 WHERE q.client_id=$1 AND q.submission_key=$2`, operatorWorkspace, application.submissionKey("request"),
		application.submissionKey("offer"), application.submissionKey("share")).
		Scan(&r.Request, &r.Order, &r.Acceptance, &r.Repository, &r.Closed, &r.TakenOver, &r.Proposal, &r.Event, &r.Changed)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return r, errTriageStorage
	}
	return r, nil
}

// registerInternalApplication takes the same steps as an operator who starts the project,
// offers hosting for an application that already runs, orders it as the company and
// records it as taken over. It reads what is there before each step, so it continues after
// an interruption, and it never touches what a person changed, cancelled or ended.
func (s *Foundation) registerInternalApplication(ctx context.Context, operator, client Principal, application internalApplication) error {
	state, err := s.readInternalRegistration(ctx, application)
	if err != nil {
		return err
	}
	if state.Request == "" {
		if err = s.requestInternalApplication(ctx, application); err != nil {
			return err
		}
		if state, err = s.readInternalRegistration(ctx, application); err != nil {
			return err
		}
	}
	if state.Closed {
		return nil
	}
	if state.TakenOver {
		return s.refreshInternalApplication(ctx, operator, application, state.Request)
	}
	if state.Order == "" {
		if err = s.orderInternalApplication(ctx, operator, client, application, state); err != nil {
			return err
		}
	}
	if state.Repository == "" {
		if err = s.recordProjectRepository(ctx, operator, state.Request, application.Repository, s.firstRepository(state.Request)); err != nil {
			return err
		}
	}
	return s.takeOverInternalApplication(ctx, operator, application, state.Request)
}

func (s *Foundation) refreshInternalApplication(ctx context.Context, operator Principal, application internalApplication, id string) error {
	review, err := s.beginProjectProgress(ctx, operator, id)
	if err != nil {
		return err
	}
	defer review.close()
	const refresh = `SELECT public.portal_refresh_application_details($1,$2,$3,$4::uuid,$5,$6,$7,$8,$9,$10,$11,$12)`
	actor := review.viewer
	if _, err := review.tx.Exec(review.ctx, refresh, id, actor.Issuer, actor.Subject, actor.Incarnation,
		application.submissionKey("request"), application.submissionKey("offer"), application.submissionKey("share"),
		application.submissionKey("takeover"), application.Repository, application.Product, application.Title, application.brief()); err != nil {
		return errTriageStorage
	}
	return s.finishWorkResponse(review.ctx, operator, review.tx, s.internalRegistrationReady, time.Time{}, review.viewer.Client, nil)
}

// firstRepository also refuses the write when a person chose a repository since the
// registration read the project. The next run finds that choice and keeps it.
func (s *Foundation) firstRepository(id string) workResponseCheck {
	return func(ctx context.Context, tx pgx.Tx, client string) error {
		var chosen int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM portal_work_targets WHERE request_id=$1 AND client_id=$2`, id, operatorWorkspace).Scan(&chosen); err != nil {
			return errTriageStorage
		}
		if chosen != 1 {
			return errRegistrationWaits
		}
		return s.registrationStillOn(ctx, tx, client)
	}
}

func (s *Foundation) requestInternalApplication(ctx context.Context, application internalApplication) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockWorkspace(ctx, tx, operatorWorkspace); err != nil {
			return err
		}
		if err := lockRequestIntake(ctx, tx, operatorWorkspace); err != nil {
			return err
		}
		// Registering what already runs is no new work, so an open project does not hold it back.
		if _, err := saveRequest(ctx, tx, operatorWorkspace, projectRequest{
			Key: application.submissionKey("request"), Product: application.Product, Title: application.Title,
			Brief: application.brief(), lang: "en", StartedByOperator: true,
		}); err != nil {
			return err
		}
		return s.registrationStillOn(ctx, tx, operatorWorkspace)
	})
}

func (s *Foundation) orderInternalApplication(ctx context.Context, operator, client Principal, application internalApplication, state internalRegistration) error {
	if state.Changed {
		return errRegistrationWaits // That person finishes the order too.
	}
	if state.Proposal == 0 {
		offer, ok := runningApplicationProposal(projectRequest{Product: application.Product, Title: application.Title}, "en", s.usesPaceOffer())
		if !ok {
			return errProposalConflict
		}
		offer.Key = application.submissionKey("offer")
		if err := s.persistProposalChecked(ctx, operator, state.Request, offer, s.registrationStillOn); err != nil {
			return err
		}
	}
	if state.Event == 0 {
		if err := s.persistVisibilityChecked(ctx, operator, state.Request, visibilityDecision{
			Action: "share", Proposal: 1, ExpectedProposal: 1, Key: application.submissionKey("share"),
		}, s.registrationStillOn); err != nil {
			return err
		}
	}
	if state.Acceptance == "" {
		review, err := s.prepareProposalReview(ctx, client, state.Request)
		if err != nil {
			return err
		}
		// The acceptance is bound to this review, so an offer that a person shared in the meantime is never accepted.
		if review.Proposal.Version != 1 || review.Event != 1 {
			return errRegistrationWaits
		}
		accepted, err := s.acceptProposalChecked(ctx, client, state.Request, review.Key, s.registrationStillOn)
		if err != nil {
			return err
		}
		state.Acceptance = accepted.ID
	}
	var addons []string
	if application.Pace != "" {
		pace, ok := findAddon(application.Pace)
		if !ok {
			return errProposalConflict
		}
		addons = []string{orderAddon{ID: pace.ID, Kind: pace.Kind, Quantity: 1, UnitMinor: pace.Price * 100}.Value()}
	}
	portal := s.portal.Load()
	if portal == nil {
		return errRegistrationWaits
	}
	_, termsHash := s.termsForOrder("en", false, nil)
	_, err := s.placeOrder(ctx, client, state.Request, state.Acceptance, "internal", false, false, false, addons,
		mailContext{Lang: "en", Portal: *portal, TermsHash: termsHash, Registration: true}, appointmentOrderSelection{})
	return err
}

func (s *Foundation) takeOverInternalApplication(ctx context.Context, operator Principal, application internalApplication, id string) error {
	review, err := s.beginProjectProgress(ctx, operator, id)
	if err != nil {
		return err
	}
	takenOver, err := projectTakenOver(review.ctx, review.tx, id, review.client)
	var candidate *projectHandoffCandidate
	if err == nil && takenOver {
		candidate, err = readProjectCloseoutCandidate(review, id)
	}
	review.close()
	if err != nil {
		return err
	}
	if candidate == nil {
		return errRegistrationWaits // For example while someone works on the project.
	}
	return s.recordProjectCloseout(ctx, operator, id, projectCloseoutInput{
		Key: application.submissionKey("takeover"), Outcome: "complete", Seen: candidate.Seen,
		Evidence: "Registered automatically. The application already runs at " + application.Address,
	}, s.registrationStillOn)
}
