package identity

// cspell:words afbrudt

import (
	"context"
	"embed"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/alexedwards/scs/pgxstore"
	"github.com/alexedwards/scs/v2"
	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/webapp"
	"github.com/justinas/nosurf"
	"golang.org/x/oauth2"
)

//go:embed web/*
var browserFiles embed.FS

// presentationAssets are the only files served from web/, never template
// source: the stylesheets, the scripts, and the Devantler Tech tab icon and
// wordmarks, each with its content type.
var presentationAssets = map[string]string{
	"portal.css":          "text/css; charset=utf-8",
	"chat.css":            "text/css; charset=utf-8",
	"portal.js":           "text/javascript; charset=utf-8",
	"trustpilot-link.css": "text/css; charset=utf-8",
	"icon.png":            "image/png",
	"logo-dark.svg":       "image/svg+xml",
	"logo-light.svg":      "image/svg+xml",
}

// browserPage renders every private page with portal links under "/portal".
var browserPage = pages(internalRoot, "", webapp.ReleaseVersion{})

// templateFuncs binds portal navigation and shared presentation helpers.
// The public origin is empty when both surfaces share a host.
func templateFuncs(root, site string, version webapp.ReleaseVersion) template.FuncMap {
	return template.FuncMap{"root": func() string { return root }, "public": func(lang string) string {
		if lang == "da" {
			return site + "/da/"
		}
		return site + "/"
	}, "cardPaymentMethods": cardPaymentMethods, "paceChoiceTerm": paceChoiceTerm, "releaseVersion": func() webapp.ReleaseVersion { return version },
		"copenhagenTime": func(stamp time.Time) time.Time { return stamp.In(copenhagen) },
		"danishTime":     danishTime,
		"dkk":            dkk,
	}
}

// pages parses the private templates. They write portal links as {{root}}: "/portal"
// when the portal shares a host with the public site, "" when it has its own host;
// links to the public website use {{public .Lang}}.
func pages(root, site string, version webapp.ReleaseVersion) *template.Template {
	return template.Must(template.New("portal").Funcs(templateFuncs(root, site, version)).ParseFS(browserFiles, "web/portal.html", "web/chat.html", "web/agent-activity.html", "web/operator.html", "web/operator-workspaces.html", "web/operator-customers.html", "web/contact.html", "web/requests.html", "web/triage.html", "web/work-review.html", "web/included-tasks.html", "web/issue-report.html", "web/sign-up.html", "web/project-news.html", "web/project-hours.html", "web/website-materials.html", "web/hosting-intake.html", "web/existing-project.html", "web/repositories.html"))
}

// internalRoot is where every private route is registered and gated.
const internalRoot = "/portal"

type browser struct {
	foundation *Foundation
	sessions   *scs.SessionManager
	csrf       *nosurf.CSRFHandler
	oauth      oauth2.Config
	origin     string
	// atRoot serves the portal at the root of its own host: visitors see "/sign-in"
	// for the internal "/portal/sign-in". Routes and gates stay on internal paths.
	atRoot bool
	page   *template.Template
	// agentView marks the copy that renders pages for agent views: its principal
	// comes only from the verified view, and every page model is redacted.
	agentView bool
	// agent and agentRoutes serve page requests that carry a bearer credential.
	agent       *browser
	agentRoutes *routeTable
}

// Browser constructs the application HTTP surface, without starting a listener,
// migrating a database or enabling a flag. Only one fixed HTTPS callback is used.
// Private routes disappear when portal-identity is missing, false or erroneous.
func (s *Foundation) Browser(callbackURL, clientSecret string) (http.Handler, error) {
	u, err := url.Parse(callbackURL)
	if s == nil || s.pool == nil || s.broker == nil || s.broker.verifier == nil || s.broker.client == nil || clientSecret == "" || err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != internalRoot+"/callback" && u.Path != "/callback") || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
		return nil, ErrDenied
	}
	issuer, err := url.Parse(s.broker.issuer)
	if err != nil || issuer.Scheme != "https" || issuer.Host == "" || issuer.User != nil || issuer.RawQuery != "" || issuer.Fragment != "" {
		return nil, ErrDenied
	}
	csp := "default-src 'none'; style-src 'self'; script-src 'self'; img-src 'self'; form-action 'self' https://" + issuer.Host + "; frame-ancestors 'none'; base-uri 'none'"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var allowed bool
	err = s.pool.QueryRow(ctx, `SELECT has_table_privilege(current_user,'portal_sessions','SELECT') AND has_table_privilege(current_user,'portal_sessions','INSERT') AND has_table_privilege(current_user,'portal_sessions','UPDATE') AND has_table_privilege(current_user,'portal_sessions','DELETE')`).Scan(&allowed)
	if err != nil || !allowed {
		return nil, ErrDenied
	}
	sm := scs.New()
	// scs.New starts a cleanup worker for its default in-memory store, which is
	// replaced below and never used. Stop it so construction leaves no goroutine.
	// Stopping immediately is race-free only from scs revision c45a9d1 (pinned in
	// go.mod), which creates the stop channel before starting the worker.
	if unused, ok := sm.Store.(interface{ StopCleanup() }); ok {
		unused.StopCleanup()
	}
	// No background logging of raw store errors. Expired rows never authenticate;
	// scheduled retention/cleanup belongs to the eventual production operator.
	sm.Store = pgxstore.NewWithConfig(s.pool, pgxstore.Config{TableName: "portal_sessions"})
	sm.HashTokenInStore = true
	sm.Lifetime = 30 * time.Minute
	// Read-only requests do not rewrite durable authority, preventing an in-flight
	// page render from resurrecting a token deleted by logout/rotation.
	sm.IdleTimeout = 0
	sm.Cookie.Name = "__Host-portal_session"
	sm.Cookie.Path = "/"
	sm.Cookie.Secure = true
	sm.Cookie.HttpOnly = true
	sm.Cookie.SameSite = http.SameSiteLaxMode
	sm.Cookie.Persist = false
	atRoot := u.Path == "/callback"
	if atRoot && s.site == "" {
		return nil, ErrDenied
	}
	b := &browser{foundation: s, sessions: sm, origin: "https://" + u.Host, oauth: oauth2.Config{ClientID: s.broker.clientID, ClientSecret: clientSecret, Endpoint: s.broker.endpoint, RedirectURL: callbackURL, Scopes: []string{oidcScope}}}
	b.atRoot = atRoot
	root := b.origin + b.base()
	s.portal.Store(&root)
	site := ""
	if atRoot {
		site = s.site
	}
	b.page = pages(b.base(), site, s.releaseVersion)
	sm.ErrorFunc = func(w http.ResponseWriter, r *http.Request, _ error) {
		w.Header().Del("Location")
		b.render(w, r, 503, "unavailable", "", "")
	}
	table, err := b.routes()
	if err != nil {
		return nil, err
	}
	// Agent views use the same handlers and templates through their own copy, so
	// a page cannot tell them apart except by the principal and the redaction.
	agent := *b
	agent.agentView = true
	if b.agentRoutes, err = agent.routes(); err != nil {
		return nil, err
	}
	b.agent = &agent
	routes := b.withCompanyWorkspace(table, b.withHostingIntakeUpload(b.withCSRF(b.redirectBookmarks(table))))
	secured := b.loadSession(routes)
	gated := func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		w = b.withMissingPages(w, r)
		if !s.ready(r.Context()) {
			http.NotFound(w, r)
			return
		}
		// Every request with a bearer outside the operator API is an agent page view.
		// It checks its own page switches so that a refusal is recorded too.
		agentPage := len(r.Header.Values("Authorization")) > 0 && !strings.HasPrefix(r.URL.Path, operatorAPIRoot+"/")
		if !agentPage && !s.browserRouteAvailable(r) {
			http.NotFound(w, r)
			return
		}
		// Do not trust caller-controlled Host or forwarded-origin headers.
		if r.Host != u.Host {
			http.Error(w, "Portal unavailable", 421)
			return
		}
		// An agent page view is answered before any form handling. It never falls
		// back to the browser session, whatever the credential's result, and never
		// reads a body.
		if agentPage {
			b.serveAgentPage(w, r)
			return
		}
		// The panel polls the same portal origin. No chat server is a browser destination.
		switch table.audience(r) {
		case customerAudience, companyCustomerAudience:
			if s.chatReady(r.Context()) {
				w.Header().Set("Content-Security-Policy", csp+"; connect-src 'self'")
			}
		}
		// Stripe signs its webhook; it carries no session, CSRF token or Origin.
		if r.URL.Path == "/portal/stripe/webhook" {
			b.stripeWebhook(w, r)
			return
		}
		if r.URL.Path == companyStripeWebhookPath {
			b.companyStripeWebhook(w, r)
			return
		}
		// GitHub signs its messages in the same way.
		if r.URL.Path == repositoryWebhookPath {
			b.repositoryWebhook(w, r)
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			limit := int64(8192)
			withFile := false
			if r.Method == http.MethodPost && r.URL.Path == hostingIntakePath {
				limit = hostingIntakeFormLimit
			}
			// A 1,200-character Unicode brief can expand under native form encoding, and
			// so can an answer of 1,000 characters.
			requestPath, requestPrefix := strings.CutPrefix(r.URL.Path, "/portal/requests/")
			var materialsFile string
			if r.Method == http.MethodPost && requestPrefix {
				materialsFile = websiteMaterialsFile(requestPath)
			}
			editID, editPath := strings.CutSuffix(requestPath, "/edit")
			operatorID, operatorEdit := strings.CutPrefix(editID, operatorRequestInbox+"/")
			answerID, answerPath := strings.CutSuffix(requestPath, "/progress-answer")
			requestText := r.Method == http.MethodPost && (operatorEdit && editPath && opaqueRequestID.MatchString(operatorID) ||
				requestPrefix && (editPath && opaqueRequestID.MatchString(editID) || answerPath && opaqueRequestID.MatchString(answerID)))
			if r.URL.Path == "/portal/requests" || r.URL.Path == existingProjectPath || r.URL.Path == startProjectPath || requestText ||
				(strings.HasPrefix(r.URL.Path, "/portal/operator/requests/") && strings.HasSuffix(r.URL.Path, "/included-tasks")) ||
				// A status has a message of 1,000 characters and a link of 2,000 bytes.
				(strings.HasPrefix(r.URL.Path, "/portal/operator/requests/") && strings.HasSuffix(r.URL.Path, "/progress")) {
				limit = 20000
			}
			if r.Method == http.MethodPost && r.URL.Path == "/portal/requests" {
				// A first request also says who the customer is, in up to 780 characters.
				limit = 32 * 1024
			}
			if newsID, newsForm := strings.CutSuffix(requestPath, "/news"); r.Method == http.MethodPost && requestPrefix && newsForm && opaqueRequestID.MatchString(newsID) {
				// A post has a text of 10,000 characters in up to two languages, and a form can
				// encode each as four percent-escaped UTF-8 bytes. The page makes a picture
				// smaller than 2 MB before it sends it.
				limit = (256 + 2048) * 1024
				withFile = strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data")
			}
			if materialsFile != "" {
				if !s.websiteMaterialsReady(r.Context()) {
					http.NotFound(w, r)
					return
				}
				limit = websiteUploadLimits[materialsFile] + 4096
				withFile = strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data")
			}
			if materialsID, materialsForm := strings.CutSuffix(requestPath, "/materials"); r.Method == http.MethodPost && requestPrefix && materialsForm && opaqueRequestID.MatchString(materialsID) {
				// Four 1,000-character fields can encode each code point as twelve bytes.
				limit = 50 * 1024
			}
			if r.URL.Path == hostingNoticePath || r.URL.Path == issueReportPath {
				// The explanation and the exact address may contain encoded Unicode.
				limit = 54 * 1024
			}
			if r.Method == http.MethodPost && r.URL.Path == hostingNoticeInbox {
				// Four text fields allow 4,500 Unicode code points combined. A
				// form can encode each as four percent-escaped UTF-8 bytes.
				limit = 54 * 1024
			}
			if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, operatorRequestInbox+"/") &&
				strings.HasSuffix(r.URL.Path, "/work-approvals") {
				// The saved delivery record holds at most 16 KiB, and a form can
				// encode each of its bytes as three characters.
				limit = 54 * 1024
			}
			if strings.HasPrefix(r.URL.Path, operatorRequestInbox+"/") &&
				strings.HasSuffix(r.URL.Path, "/proposals") {
				// The common offer fields and either appointment terms or a
				// hosting schedule allow 7,600 runes that can use up to
				// 12 URL-encoded bytes each, plus the form's other fields.
				limit = 96 * 1024
			}
			if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, operatorAPIRoot+"/offer-drafts/") &&
				opaqueRequestID.MatchString(strings.TrimPrefix(r.URL.Path, operatorAPIRoot+"/offer-drafts/")) {
				// JSON can encode a supplementary rune as a pair of hex escapes.
				limit = 48 * 1024
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			if origin := r.Header.Get("Origin"); origin != "" && origin != b.origin {
				// The page names the language that the form was sent in.
				_ = r.ParseForm()
				b.render(w, r, 403, "error", "", "")
				return
			}
			// The CSRF check reads its token from the parsed upload form.
			if withFile {
				if err := r.ParseMultipartForm(limit); err != nil {
					var tooLarge *http.MaxBytesError
					if materialsFile != "" && errors.As(err, &tooLarge) {
						writeWebsiteUploadTooLarge(w, r, materialsFile)
						return
					}
					b.render(w, r, http.StatusBadRequest, "error", "", "")
					return
				}
			}
			// Session and CSRF middleware copy the request and consume its body.
			// Keep the bounded form on the copy used by the missing-page handler too.
			_, html := w.(*missingPages)
			if _, order := submittedOrder(r); order || (html && r.Method == http.MethodPost) {
				if err := r.ParseForm(); err != nil {
					b.render(w, r, http.StatusBadRequest, "error", "", "")
					return
				}
			}
		}
		// Bearer API calls authenticate independently of browser cookies. Only
		// this API namespace bypasses session/CSRF middleware; operatorCall still
		// verifies the machine proof and exact action before running anything.
		if strings.HasPrefix(r.URL.Path, operatorAPIRoot+"/") && len(r.Header.Values("Authorization")) > 0 {
			if !s.browserRouteAvailable(r) {
				http.NotFound(w, r)
				return
			}
			table.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	}
	// Decision requests load their session before the shared feature checks.
	decisions := b.loadSession(b.captureProposalDecisionSession(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gated(w, r, routes)
	})))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atRoot {
			r, w = b.internal(r), rootRedirects{w}
		}
		w.Header().Set("Cache-Control", "no-store")
		// no-referrer forces native form POST Origin to "null". strict-origin
		// preserves same-origin CSRF checks without sharing callback paths/tokens.
		w.Header().Set("Referrer-Policy", "strict-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", csp)
		if proposalDecisionRequest(r) {
			decisions.ServeHTTP(w, r)
			return
		}
		gated(w, r, secured)
	}), nil
}

// Older sessions kept a full operator identity under this marker. Destroy
// them before interpreting any claims, including on decision requests.
const previewSessionKey = "preview_membership_incarnation"

func (b *browser) loadSession(next http.Handler) http.Handler {
	return b.sessions.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b.sessions.Exists(r.Context(), previewSessionKey) {
			if err := b.sessions.Destroy(r.Context()); err != nil {
				http.Error(w, "Portal unavailable", http.StatusServiceUnavailable)
				return
			}
			http.Redirect(w, r, "/portal/sign-in?lang="+language(r), http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	}))
}

const operatorRequestInbox = "/portal/operator/requests"

// Discard old IDs and filters. A bookmark must never replay a form.
func (b *browser) redirectBookmarks(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			path := r.URL.Path
			target := ""
			switch {
			case path == "/portal/operator/practice" || strings.HasPrefix(path, "/portal/operator/practice/"):
				target = operatorRequestInbox
			case path == "/portal/operator/support" || path == "/portal/preview" || strings.HasPrefix(path, "/portal/preview/"):
				target = "/portal/operator"
			}
			if target != "" {
				if _, err := b.foundation.triageMembership(r.Context(), b.principal(r.Context())); err != nil {
					b.triageError(w, r, err)
					return
				}
				http.Redirect(w, r, target+"?lang="+language(r), http.StatusSeeOther)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (b *browser) withCSRF(handler http.Handler) http.Handler {
	csrf := nosurf.New(handler)
	csrf.SetBaseCookie(http.Cookie{Name: "__Host-portal_csrf", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 1800})
	csrf.SetFailureHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { b.render(w, r, 403, "error", "", "") }))
	b.csrf = csrf
	return csrf
}

func (s *Foundation) browserRouteAvailable(r *http.Request) bool {
	path, ctx := r.URL.Path, r.Context()
	switch {
	case path == chatPath || path == announcementsPath || path == announcementsPath+"/forward":
		return s.chatReady(ctx)
	case path == hostingNoticePath || path == hostingNoticeInbox || path == hostingNoticeOutcomePath ||
		path == hostingNoticeRecipientPath || path == hostingNoticeStatementPath ||
		path == hostingToldPath || path == hostingComplaintPath:
		return s.hostingNoticesReady(ctx)
	case path == issueReportPath:
		return r.Method == http.MethodGet || r.Method == http.MethodHead || s.issueReportsReady(ctx)
	case path == signUpPath || path == signUpConfirmPath:
		return s.signUpReady(ctx)
	case path == issueReportInbox:
		return s.issueReportsReady(ctx)
	case path == introductionCancellationPath:
		return s.appointmentCancellationReady(ctx)
	case path == hostingIntakePath:
		return s.hostingIntakeReady(ctx)
	case path == repositoriesPath || strings.HasPrefix(path, repositoriesPath+"/"):
		return s.repositoriesReady(ctx)
	case path == "/portal/requests" || strings.HasPrefix(path, "/portal/requests/"):
		return s.requestsReady(ctx)
	case path == "/portal/contact/verify":
		return s.contactVerificationReady(ctx)
	case path == reviewInvitationPreferencesPath || path == operatorReviewEmailOptOutPath:
		return s.reviewInvitationPreferencesReady(ctx)
	case path == "/portal/operator/requests" || path == "/portal/operator/projects/new" || strings.HasPrefix(path, "/portal/operator/requests/"):
		if !s.triageReady(ctx) {
			return false
		}
		switch {
		case strings.HasSuffix(path, "/proposals"):
			return s.proposalsReady(ctx)
		case strings.HasSuffix(path, "/proposal-visibility"):
			return s.sharingReady(ctx)
		case strings.HasSuffix(path, "/work-review"), strings.HasSuffix(path, "/work-approvals"), strings.HasSuffix(path, "/work-revocations"):
			return s.workApprovalGate(ctx)
		}
	}
	return true
}

const oidcScope = "openid"

// internal maps a root-mounted request onto the internal route it names, so every
// registration and gate below sees one path space. "/sign-in" becomes
// "/portal/sign-in"; a visitor path that already starts with "/portal" maps to
// "/portal/portal/..." and matches nothing.
func (b *browser) internal(r *http.Request) *http.Request {
	p := internalRoot + r.URL.Path
	mapped := new(http.Request)
	*mapped = *r
	u := *r.URL
	u.Path, u.RawPath = p, ""
	mapped.URL = &u
	return mapped
}

// pageTemplates executes one named page with its model.
type pageTemplates interface {
	ExecuteTemplate(w io.Writer, name string, data any) error
}

// templates is this portal's template set; a browser assembled without Browser
// (as some tests do) renders with the shared "/portal" set. An agent view's copy
// replaces customer data in every page model before it is executed.
func (b *browser) templates() pageTemplates {
	page := b.page
	if page == nil {
		page = browserPage
	}
	if b.agentView {
		return agentPageTemplates{page}
	}
	return page
}

// base is the visible path prefix of every portal page: "" at the root of its own
// host, "/portal" when it shares a host with the public site.
func (b *browser) base() string {
	if b.atRoot {
		return ""
	}
	return internalRoot
}

// visible is the address a visitor uses for an internal route.
func (b *browser) visible(p string) string {
	if !b.atRoot {
		return p
	}
	return rootPath(p)
}

// rootPath drops the internal "/portal" segment from a local path and keeps any query.
func rootPath(p string) string {
	switch {
	case p == internalRoot:
		return "/"
	case strings.HasPrefix(p, internalRoot+"/"):
		return p[len(internalRoot):]
	case strings.HasPrefix(p, internalRoot+"?"):
		return "/" + p[len(internalRoot):]
	}
	return p
}

// rootRedirects rewrites a local redirect to its visible address. Redirects to
// another origin, such as the identity broker, are left alone.
type rootRedirects struct{ http.ResponseWriter }

func (w rootRedirects) WriteHeader(status int) {
	if location := w.Header().Get("Location"); location != "" {
		w.Header().Set("Location", rootPath(location))
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w rootRedirects) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// routes is the single method-aware registration used by the secured Browser, the
// agent page views and the rendered-link contract. Registration is not
// authentication evidence.
func (b *browser) routes() (*routeTable, error) {
	routes := newRouteTable()
	routes.handle(entryAudience, "GET /portal/sign-in", b.signIn)
	routes.handle(entryAudience, "POST /portal/sign-in/retry", b.retrySignIn)
	routes.handle(entryAudience, "GET /portal/operator/sign-in", b.operatorSignIn)
	routes.handle(entryAudience, "GET /portal/signed-out", b.signedOut)
	routes.handle(entryAudience, "GET /portal/callback", b.callback)
	routes.handle(entryAudience, "GET "+signUpPath, b.signUp)
	routes.handle(entryAudience, "POST "+signUpPath, b.submitSignUp)
	routes.handle(entryAudience, "GET "+signUpConfirmPath, b.signUpConfirmation)
	routes.handle(entryAudience, "POST "+signUpConfirmPath, b.confirmSignUp)
	// Public feedback is available across sign-in and customer pages.
	routes.handle(sharedAudience, "GET "+hostingNoticePath, b.issueReportPageHandler)
	routes.handle(sharedAudience, "POST "+hostingNoticePath, b.submitIssueReport)
	// A customer's website fetches its own news, without a sign-in.
	routes.handle(sharedAudience, "GET /portal/news/{address}", b.publicNews)
	routes.handle(sharedAudience, "GET /portal/news/{address}/hours", b.publicOpeningHours)
	routes.handle(sharedAudience, "GET /portal/news/{address}/{picture}", b.publicNewsPicture)
	routes.handle(sharedAudience, "GET "+issueReportPath, b.issueReportPageHandler)
	routes.handle(sharedAudience, "POST "+issueReportPath, b.submitIssueReport)
	routes.handle(companyCustomerAudience, "GET /portal/{$}", b.home)
	routes.handle(customerAudience, "GET /portal/workspaces", b.customerWorkspaces)
	routes.handle(customerAudience, "POST /portal/workspaces/open", b.openCustomerWorkspace)
	routes.handle(customerAudience, "GET "+chatPath, b.chatPage)
	routes.handle(customerAudience, "GET "+announcementsPath, b.chatPage)
	routes.handle(customerAudience, "POST "+chatPath, b.chatPage)
	routes.handle(customerAudience, "POST "+announcementsPath+"/forward", b.chatPage)
	routes.handle(customerAudience, "GET "+reviewInvitationPreferencesPath, b.reviewInvitationPreferences)
	routes.handle(customerAudience, "POST "+reviewInvitationPreferencesPath, b.optOutOfReviewInvitations)
	routes.handle(customerAudience, "GET /portal/appointments", b.appointmentHistory)
	routes.handle(customerAudience, "GET /portal/appointments/new", b.appointmentBookingPage)
	routes.handle(customerAudience, "POST /portal/appointments/new", b.bookIntroduction)
	routes.handle(customerAudience, "POST "+introductionCancellationPath, b.cancelAppointmentIntroduction)
	routes.handle(operatorAudience, "GET /portal/operator", b.operator)
	routes.handle(operatorAudience, "GET /portal/operator/audit", b.operatorAuditPage)
	routes.handle(operatorAudience, "GET /portal/operator/calendar-conflicts", b.operatorCalendarConflicts)
	routes.handle(operatorAudience, "GET "+hostingNoticeInbox, b.operatorIssueReports)
	routes.handle(operatorAudience, "POST "+hostingNoticeInbox, b.recordHostingNoticeDecision)
	routes.handle(operatorAudience, "POST "+hostingNoticeOutcomePath, b.queueHostingNoticeOutcome)
	routes.handle(operatorAudience, "POST "+hostingNoticeRecipientPath, b.operatorIssueReports)
	routes.handle(operatorAudience, "POST "+hostingNoticeStatementPath, b.queueHostingNoticeStatement)
	routes.handle(operatorAudience, "POST "+hostingToldPath, b.recordHostingTold)
	routes.handle(operatorAudience, "POST "+hostingComplaintPath, b.recordHostingComplaint)
	routes.handle(operatorAudience, "GET "+issueReportInbox, b.operatorIssueReports)
	routes.handle(operatorAudience, "GET /portal/operator/customers", b.operatorCustomersPage)
	routes.handle(operatorAudience, "GET "+customerAccountsPath, b.operatorCustomerAccountsPage)
	routes.handle(operatorAudience, "POST "+operatorReviewEmailOptOutPath, b.recordRequestedReviewEmailOptOut)
	routes.handle(operatorAudience, "POST /portal/operator/customers/cleanup", b.operatorAPI(operatorRoute{
		method: "POST", action: "invitations.cleanup", run: (*browser).cleanupCustomerInvitations,
	}))
	routes.handle(operatorAudience, "POST /portal/operator/customers/purge", b.operatorAPI(operatorRoute{
		method: "POST", action: "workspaces.purge", run: (*browser).purgeClosedWorkspace,
	}))
	routes.handle(operatorAudience, "POST "+customerWorkspacePath+"/archive", b.operatorAPI(operatorRoute{
		method: "POST", action: archiveWorkspaceAction, run: (*browser).archiveWorkspace,
	}))
	routes.handle(operatorAudience, "POST "+customerWorkspacePath+"/reopen", b.operatorAPI(operatorRoute{
		method: "POST", action: reopenWorkspaceAction, run: (*browser).archiveWorkspace,
	}))
	routes.handle(operatorAudience, "POST /portal/operator/customers/billing-contact", b.operatorAPI(operatorRoute{
		method: "POST", action: linkBillingContactAction, run: (*browser).linkWorkspaceBillingContact,
	}))
	routes.handle(operatorAudience, "POST "+recordReturnedEmailPath, b.operatorAPI(operatorRoute{
		method: "POST", action: recordReturnedEmailAction, run: (*browser).recordReturnedEmail,
	}))
	routes.handle(operatorAudience, "POST "+handleReturnedEmailPath, b.operatorAPI(operatorRoute{
		method: "POST", action: handleReturnedEmailAction, run: (*browser).handleReturnedEmail,
	}))
	routes.handle(operatorAudience, "POST "+startProjectPath, b.operatorAPI(operatorRoute{
		method: "POST", action: startProjectAction, run: (*browser).startProject,
	}))
	routes.handle(operatorAudience, "GET /portal/operator/invitations/new", b.operatorInvitationPage)
	for _, route := range operatorRoutes {
		routes.handle(operatorAudience, route.method+" "+operatorAPIRoot+route.path, b.operatorAPI(route))
	}
	routes.handle(operatorAudience, "POST /portal/operator/requests/archive", b.archiveProjects)
	routes.handle(operatorAudience, "POST /portal/operator/requests/delete", b.removeProjects)
	routes.handle(operatorAudience, "GET /portal/operator/projects/new", b.newOperatorProject)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/edit", b.editOperatorProject)
	routes.handle(operatorAudience, "GET /portal/operator/requests", b.triageList)
	routes.handle(operatorAudience, "GET /portal/operator/requests/{id}", b.triageDetail)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/hosting-periods", b.submitHostingPeriod)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/hosting-period-revisions", b.submitHostingRevision)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/proposals", b.submitProposal)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/proposal-visibility", b.submitVisibility)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/progress", b.submitProjectProgress)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/handoff", b.submitProjectHandoff)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/delivery", b.submitWorkResponse("operator", "delivery"))
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/question", b.submitWorkResponse("operator", "question"))
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/closeout", b.submitProjectCloseout)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/feedback-handled", b.submitFeedbackHandled)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/repository", b.submitProjectRepository)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/content-inventory", b.submitProjectContentInventory)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/news", b.submitNewsLanguages)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/website", b.submitHostedWebsite)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/hosted-domain", b.submitHostedDomain)
	routes.handle(operatorAudience, "POST "+markAskedKindPath, b.operatorAPI(operatorRoute{
		method: "POST", action: markAskedKindAction, run: (*browser).saveAskedKind,
	}))
	routes.handle(operatorAudience, "POST "+countAskedKindPath, b.operatorAPI(operatorRoute{
		method: "POST", action: countAskedKindAction, run: (*browser).saveAskedKind,
	}))
	routes.handle(operatorAudience, "GET /portal/operator/requests/{id}/included-tasks", b.showIncludedTasks)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/included-tasks", b.submitIncludedTask)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/included-task-revocations", b.submitIncludedTaskRevocation)
	routes.handle(operatorAudience, "GET /portal/operator/requests/{id}/work-review", b.showWorkReview)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/work-approvals", b.approveWork)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/work-revocations", b.revokeWork)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/order-end", b.endOrder)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/order-completion", b.completeOrder)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/finished", b.finishRequest)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/pace-review", b.submitPaceReview)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/work-answer", b.submitWorkAnswer)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/work-pause", b.submitWorkPause)
	routes.handle(operatorAudience, "POST /portal/operator/work-pause", b.submitWorkPause)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/pace-release", b.submitPaceRelease)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/addon-end", b.confirmBillingEnd(true))
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/addon-removals", b.retryAddonRemovals)
	routes.handle(operatorAudience, "POST /portal/operator/requests/{id}/withdrawal-settlement", b.settleWithdrawal)
	routes.handle(companyCustomerAudience, "GET /portal/contact", b.contact)
	routes.handle(companyCustomerAudience, "POST /portal/contact", b.updateContact)
	routes.handle(customerAudience, "POST /portal/contact/verify", b.beginContactVerification)
	routes.handle(companyCustomerAudience, "GET /portal/requests", b.requests)
	routes.handle(companyCustomerAudience, "GET /portal/requests/new", b.newRequest)
	routes.handle(customerAudience, "GET "+existingProjectPath, b.showExistingProject)
	routes.handle(customerAudience, "POST "+existingProjectPath, b.submitExistingProject)
	routes.handle(customerAudience, "GET "+repositoriesPath, b.showRepositories)
	routes.handle(customerAudience, "POST "+repositoriesPath, b.pickRepository)
	routes.handle(customerAudience, "POST "+repositoriesPath+"/connect", b.beginRepositoryVisit)
	routes.handle(customerAudience, "POST "+repositoriesPath+"/install", b.beginRepositoryInstallation)
	routes.handle(customerAudience, "GET "+repositoriesPath+"/return", b.endRepositoryVisit)
	routes.handle(customerAudience, "GET "+chooseRepositoryPath, b.chooseRepository)
	routes.handle(customerAudience, "POST "+repositoriesPath+"/disconnect", b.disconnectChosenRepository)
	routes.handle(customerAudience, "POST "+repositoriesPath+"/application-file", b.prepareRepositoryApplicationFile)
	routes.handle(customerAudience, "POST "+repositoriesPath+"/request-preview", b.previewRepositoryRequest)
	routes.handle(customerAudience, "GET "+hostingIntakePath, b.showHostingIntake)
	routes.handle(customerAudience, "POST "+hostingIntakePath, b.checkHostingIntake)
	routes.handle(companyCustomerAudience, "GET /portal/requests/{id}", b.requestReceipt)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/feedback", b.submitProjectFeedback)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/progress-answer", b.submitProgressAnswer)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/code", b.downloadProjectCode)
	routes.handle(companyCustomerAudience, "GET /portal/requests/{id}/news", b.showNews)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/news", b.submitNews)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/news/removal", b.submitNewsRemoval)
	routes.handle(companyCustomerAudience, "GET /portal/requests/{id}/hours", b.showOpeningHours)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/hours", b.submitOpeningHours)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/hours/days", b.submitOtherDay)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/hours/days/removal", b.submitOtherDayRemoval)
	routes.handle(companyCustomerAudience, "GET /portal/requests/{id}/materials", b.showWebsiteMaterials)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/materials", b.submitWebsiteMaterials)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/materials/complete", b.completeWebsiteMaterials)
	routes.handle(companyCustomerAudience, "GET /portal/requests/{id}/materials/logo", b.showWebsiteLogo)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/materials/logo", b.submitWebsiteLogo)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/materials/photos", b.submitWebsitePhoto)
	routes.handle(companyCustomerAudience, "GET /portal/requests/{id}/materials/photos/{photo}", b.showWebsitePhoto)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/materials/photos/{photo}", b.submitWebsitePhoto)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/materials/photos/{photo}/remove", b.removeWebsitePhoto)
	routes.handle(companyCustomerAudience, "GET /portal/requests/{id}/edit", b.editRequest)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/edit", b.submitRequestRevision)
	routes.handle(companyCustomerAudience, "GET /portal/requests/{id}/agreement", b.downloadOrderAgreement)
	routes.handle(companyCustomerAudience, "GET /portal/requests/{id}/cancellation", b.cancellation)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/cancellation", b.cancellation)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/proposal-review", b.reviewProposal)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/proposal-acceptance", b.confirmProposal)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/proposal-decline", b.confirmProposalDecline)
	routes.handle(companyCustomerAudience, "GET /portal/requests/{id}/proposal-decline/{version}/receipt", b.downloadProposalDecline)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/orders", b.submitOrder)
	routes.handle(customerAudience, "GET /portal/requests/{id}/invoices/{period}", b.openInvoice)
	routes.handle(customerAudience, "POST /portal/requests/{id}/pace-change", b.confirmPaceChange)
	routes.handle(customerAudience, "GET /portal/requests/{id}/pace-change/{change}/agreement", b.downloadPaceAgreement)
	routes.handle(customerAudience, "POST /portal/requests/{id}/pace-change/{change}/receipt", b.acknowledgePaceReceipt)
	routes.handle(customerAudience, "POST /portal/requests/{id}/pace-change/withdrawal", b.withdrawPaceChange)
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/order-end", b.confirmBillingEnd(false))
	routes.handle(companyCustomerAudience, "POST /portal/requests/{id}/withdrawal", b.withdrawClientOrder)
	routes.handle(companyCustomerAudience, "POST /portal/requests", b.submitRequest)
	routes.handle(operatorAudience, "POST "+companyEnterPath, b.enterCompanyWorkspace)
	routes.handle(sharedAudience, "POST "+companyLeavePath, b.leaveCompanyWorkspace)
	routes.handle(sharedAudience, "POST /portal/logout", b.logout)
	for name, contentType := range presentationAssets {
		data, err := browserFiles.ReadFile("web/" + name)
		if err != nil {
			return nil, ErrDenied
		}
		routes.handle(sharedAudience, "GET /portal/assets/"+name, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			_, _ = w.Write(data)
		})
	}
	return routes, nil
}

// language selects presentation only; neither query, form data nor headers grant
// access. A choice in the query or form wins. Without one, for example right after
// an invitation, the browser's first language decides.
func language(r *http.Request) string {
	lang := r.URL.Query().Get("lang")
	if lang == "" {
		lang = r.PostForm.Get("lang")
	}
	if lang == "da" || (lang == "" && strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "da")) {
		return "da"
	}
	return "en"
}

// refusalLimit and refusalWindow bound the refused round trips one browser can
// make: the third refusal within ten minutes shows one static page instead.
const (
	refusalLimit  = 3
	refusalWindow = 10 * time.Minute
)

// refusals returns this browser's current refusal count and when it started,
// starting afresh once the window has passed.
func (b *browser) refusals(ctx context.Context) (int, int64) {
	count, since := b.sessions.GetInt(ctx, "refused"), b.sessions.GetInt64(ctx, "refused_since")
	if since == 0 || time.Since(time.Unix(since, 0)) > refusalWindow {
		return 0, 0
	}
	return count, since
}

// signIn uses the same ZITADEL login for customers and operators. During
// rollout the old broker page remains available until an operator is linked.
func (b *browser) signIn(w http.ResponseWriter, r *http.Request) {
	connector := customeridentity.ZitadelConnectorID
	if b.foundation.legacyOperatorSignIn() {
		connector = ""
	}
	b.startSignIn(w, r, connector)
}

// operatorSignIn keeps existing bookmarks usable through the transition.
func (b *browser) operatorSignIn(w http.ResponseWriter, r *http.Request) {
	if !b.foundation.legacyOperatorSignIn() {
		b.signIn(w, r)
		return
	}
	b.startSignIn(w, r, customeridentity.PlatformConnectorID)
}

// startSignIn sends the browser to one of the broker's connectors. The connector
// choice is not bound to the attempt, so the callback decides by the returned
// subject instead. A current member goes home, so a link here cannot sign anyone
// out. A browser that keeps being refused gets one static page, never a loop.
func (b *browser) startSignIn(w http.ResponseWriter, r *http.Request, connector string) {
	_, _, err := b.foundation.membership(r.Context(), b.principal(r.Context()))
	if b.agentView {
		// An agent view never signs in: it starts no login attempt and is never sent
		// to the identity provider, whatever happened to its selected membership.
		if err != nil && !errors.Is(err, ErrDenied) {
			b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
			return
		}
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	switch {
	case err == nil:
		http.Redirect(w, r, b.signedInPage(r.Context(), b.principal(r.Context()), r.URL.Query().Get("request"))+"?lang="+language(r), http.StatusSeeOther)
		return
	case !errors.Is(err, ErrDenied):
		// A failed lookup is not a missing membership: keep the session intact.
		b.render(w, r, 503, "unavailable", "", "")
		return
	}
	refused, since := b.refusals(r.Context())
	if refused >= refusalLimit {
		b.render(w, r, 403, "no-access", "", "")
		return
	}
	a, err := b.foundation.Begin(r.Context())
	if err != nil {
		b.render(w, r, 503, "unavailable", "", "")
		return
	}
	// Starting a new sign-in intentionally removes any old authenticated identity.
	if err = b.renewEmptySession(r.Context()); err != nil {
		b.render(w, r, 503, "unavailable", "", "")
		return
	}
	b.sessions.Put(r.Context(), "browser", a.BrowserBinding)
	b.sessions.Put(r.Context(), "lang", language(r))
	if request := signInRequest(r.URL.Query().Get("request")); request != "" {
		b.sessions.Put(r.Context(), "request", request)
	}
	if refused > 0 {
		b.sessions.Put(r.Context(), "refused", refused)
		b.sessions.Put(r.Context(), "refused_since", since)
	}
	b.sessions.SetDeadline(r.Context(), time.Now().Add(refusalWindow))
	options := []oauth2.AuthCodeOption{
		oauth2.S256ChallengeOption(a.PKCEVerifier),
		oauth2.SetAuthURLParam("nonce", a.Nonce),
	}
	if connector != "" {
		options = append(options, oauth2.SetAuthURLParam("connector_id", connector))
	}
	address := b.oauth.AuthCodeURL(a.State, options...)
	// A GET navigation may redirect across origins; only a form POST is bound
	// by form-action on every hop, which the handoff page exists for.
	http.Redirect(w, r, address, http.StatusSeeOther)
}

// signInRequest returns the project request that a sign-in link may lead back to.
// Only an opaque request ID passes, so a link never names another destination.
func signInRequest(id string) string {
	if opaqueRequestID.MatchString(id) {
		return id
	}
	return ""
}

// signedInPage is where a completed sign-in lands: the named request when p can read
// it in the current workspace, and otherwise the home page, which offers the
// customer their workspaces and invitations. An operator gets the operator's page of
// the request. Both request pages check access themselves.
func (b *browser) signedInPage(ctx context.Context, p Principal, request string) string {
	if id := signInRequest(request); id != "" {
		if _, role, err := b.foundation.membership(ctx, p); err == nil && role == "operator" {
			return "/portal/operator/requests/" + id
		}
		if rows, err := b.foundation.readRequests(ctx, p, id); err == nil && len(rows) == 1 {
			return "/portal/requests/" + id
		}
	}
	return "/portal/"
}

func (b *browser) renewEmptySession(ctx context.Context) error {
	if err := b.sessions.RenewToken(ctx); err != nil {
		return err
	}
	return b.sessions.Clear(ctx)
}

// refuse ends a sign-in that authenticated but has no membership. It shows no
// error page and keeps no identity: the portal and upstream sessions end and the
// browser returns to a fresh login. The reason is never revealed, so every
// refusal looks the same. The refusal count survives to stop a loop.
func (b *browser) refuse(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	refused, since := b.refusals(ctx)
	if refused == 0 {
		since = time.Now().Unix()
	}
	refused++
	lang := b.sessions.GetString(ctx, "lang")
	if err := b.renewEmptySession(ctx); err != nil {
		b.render(w, r, 503, "unavailable", "", "")
		return
	}
	b.sessions.Put(ctx, "refused", refused)
	b.sessions.Put(ctx, "refused_since", since)
	b.sessions.Put(ctx, "lang", lang)
	b.sessions.SetDeadline(ctx, time.Unix(since, 0).Add(refusalWindow))
	if refused >= refusalLimit {
		b.render(w, r, 403, "no-access", "", "")
		return
	}
	http.Redirect(w, r, b.endSessionAddress(b.origin+b.visible("/portal/signed-out")), http.StatusSeeOther)
}

// endSessionAddress ends the upstream session, then returns to target, which the
// upstream client must list as a post-logout address. Without upstream logout it
// is target itself.
func (b *browser) endSessionAddress(target string) string {
	if b.foundation.endSession == "" {
		return target
	}
	q := url.Values{"client_id": {b.foundation.endSessionClient}, "post_logout_redirect_uri": {target}}
	return b.foundation.endSession + "?" + q.Encode()
}

// signedOut is where the upstream logout returns after a refusal: a fresh
// sign-in, still counting refusals.
func (b *browser) signedOut(w http.ResponseWriter, r *http.Request) {
	if lang := b.sessions.GetString(r.Context(), "lang"); lang != "" && r.URL.Query().Get("lang") == "" {
		r = withLanguage(r, lang)
	}
	b.signIn(w, r)
}

// retrySignIn lets the browser explicitly restart after the automatic loop
// stops. An active session has no refusal marker and follows normal sign-in.
func (b *browser) retrySignIn(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	lang := language(r)
	if refused, _ := b.refusals(ctx); refused < refusalLimit {
		b.brokerHandoff(w, r, b.visible("/portal/sign-in")+"?lang="+lang)
		return
	}
	if err := b.renewEmptySession(ctx); err != nil {
		b.render(w, r, 503, "unavailable", "", "")
		return
	}
	b.sessions.Put(ctx, "lang", lang)
	b.sessions.SetDeadline(ctx, time.Now().Add(refusalWindow))
	b.signOutHandoff(w, r, b.origin+b.visible("/portal/signed-out"))
}

// withLanguage returns a copy of r presenting lang, without granting anything.
func withLanguage(r *http.Request, lang string) *http.Request {
	urlCopy := *r.URL
	q := urlCopy.Query()
	q.Set("lang", lang)
	urlCopy.RawQuery = q.Encode()
	r = r.Clone(r.Context())
	r.URL = &urlCopy
	return r
}

// brokerHandoff starts native navigation to the configured broker or the
// portal's own sign-in route.
// Both ordinary sign-in and purpose-bound contact proof retain the same strict CSP.
func (b *browser) brokerHandoff(w http.ResponseWriter, r *http.Request, address string) {
	// Finish the form POST in a fresh portal document. Chromium applies the
	// submitting document's form-action policy to every redirect in a broker's
	// upstream chain; a direct POST redirect would require knowing all providers.
	// Ordinary navigation keeps this boundary confined to the configured broker.
	d := b.data(r, "broker-handoff", "", "")
	d.BrokerURL = address
	b.renderPortalPage(w, http.StatusOK, d)
}

// callback consumes the attempt before exchange, verifies broker proof and
// invitation membership, then rotates into a bounded authenticated session.
func (b *browser) callback(w http.ResponseWriter, r *http.Request) {
	// Recover presentation language from the durable attempt, never authority or
	// a redirect destination. Errors retain the language the client chose.
	if lang := b.sessions.GetString(r.Context(), "lang"); lang != "" && r.URL.Query().Get("lang") == "" {
		r = withLanguage(r, lang)
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q["state"]) != 1 || len(q["code"]) != 1 || len(q["error"]) != 0 || q.Get("state") == "" || q.Get("code") == "" || len(q.Get("code")) > 4096 || len(q.Get("state")) > 128 {
		b.render(w, r, 400, "sign-in-interrupted", "", "")
		return
	}
	contactFlow := b.sessions.GetString(r.Context(), "purpose") == "contact"
	var binding contactVerification
	var nonce, verifier string
	if contactFlow {
		if !b.foundation.contactVerificationReady(r.Context()) {
			http.NotFound(w, r)
			return
		}
		binding, nonce, verifier, err = b.foundation.consumeContactVerification(r.Context(), q.Get("state"), b.sessions.GetString(r.Context(), "browser"))
	} else {
		nonce, verifier, err = b.foundation.consumeAttempt(r.Context(), q.Get("state"), b.sessions.GetString(r.Context(), "browser"))
	}
	if err != nil {
		b.render(w, r, 400, "sign-in-interrupted", "", "")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, oauth2.HTTPClient, b.foundation.broker.client)
	tokens, err := b.oauth.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(verifier))
	if err != nil {
		b.render(w, r, 400, "sign-in-interrupted", "", "")
		return
	}
	raw, ok := tokens.Extra("id_token").(string)
	if !ok {
		b.render(w, r, 400, "sign-in-interrupted", "", "")
		return
	}
	var p Principal
	var sessionDeadline time.Time
	if contactFlow {
		original := b.principal(r.Context())
		sessionDeadline = original.expires
		p, err = b.foundation.confirmContact(ctx, original, binding, raw, nonce)
	} else {
		p, err = b.foundation.completeSignInProof(ctx, nonce, raw, true)
	}
	if err != nil {
		switch {
		case contactFlow:
			b.contactVerificationFailure(w, r)
		case errors.Is(err, ErrDenied):
			b.refuse(w, r)
		default:
			b.render(w, r, 503, "unavailable", "", "")
		}
		return
	}
	lang := b.sessions.GetString(r.Context(), "lang")
	request := b.sessions.GetString(r.Context(), "request")
	if err = b.renewEmptySession(r.Context()); err != nil {
		b.render(w, r, 503, "unavailable", "", "")
		return
	}
	now := time.Now()
	if !contactFlow {
		sessionDeadline = now.Add(b.sessions.Lifetime).Truncate(time.Second)
	}
	if !now.Before(p.expires) || !now.Before(sessionDeadline) {
		b.render(w, r, http.StatusBadRequest, "sign-in-interrupted", "", "")
		return
	}
	b.sessions.Put(r.Context(), "issuer", p.issuer)
	b.sessions.Put(r.Context(), "subject", p.subject)
	b.sessions.Put(r.Context(), "expires", sessionDeadline.Unix())
	b.sessions.Put(r.Context(), "membership_incarnation", p.membershipIncarnation)
	b.sessions.Put(r.Context(), "customer_signed_in", b.foundation.isCustomerSignIn(p.subject))
	b.sessions.Put(r.Context(), "lang", lang)
	b.sessions.SetDeadline(r.Context(), sessionDeadline)
	// Retain the opaque reference until the portal deadline. The broker proof
	// was consumed at sign-in or confirmation. Incomplete sign-ins stay session-only.
	b.sessions.RememberMe(r.Context(), true)
	if lang != "da" {
		lang = "en"
	}
	destination := b.signedInPage(ctx, p, request) + "?lang="
	if contactFlow {
		destination = "/portal/contact?lang="
	}
	http.Redirect(w, r, destination+lang, http.StatusSeeOther)
}

// principal reconstructs identity only from the server-owned durable session.
func (b *browser) principal(ctx context.Context) Principal {
	if b.agentView {
		// An agent view has no session; only its verified, server-selected view counts.
		if viewer := agentViewerFrom(ctx); viewer != nil {
			return viewer.member
		}
		return Principal{}
	}
	return b.sessionPrincipal(
		b.sessions.GetString(ctx, "issuer"), b.sessions.GetString(ctx, "subject"),
		b.sessions.GetString(ctx, "membership_incarnation"), b.sessions.GetInt64(ctx, "expires"),
		b.sessions.GetString(ctx, companySessionKey),
	)
}

// This session marker records a verified customer login only. Workspace and
// operator handlers still require a current membership-bound principal.
func (b *browser) signedInCustomer(ctx context.Context) bool {
	return b.sessions.GetBool(ctx, "customer_signed_in") &&
		b.sessions.GetString(ctx, "issuer") == b.foundation.broker.issuer &&
		time.Now().Before(time.Unix(b.sessions.GetInt64(ctx, "expires"), 0)) &&
		b.foundation.isCustomerSignIn(b.sessions.GetString(ctx, "subject"))
}

func (b *browser) sessionPrincipal(issuer, subject, incarnation string, expiry int64, companyOperatorIncarnation string) Principal {
	if incarnation == "" {
		// Legacy authenticated payloads must sign in again; pre-authentication
		// sessions remain anonymous and can complete their ordinary sign-in flow.
		return Principal{}
	}
	p := Principal{issuer: issuer, subject: subject, audience: b.foundation.broker.clientID, expires: time.Unix(expiry, 0), membershipIncarnation: incarnation}
	if companyOperatorIncarnation != "" {
		p.subject = companyClientSubject(subject)
	}
	return p
}

// home rechecks current membership before rendering the client's workspace.
func (b *browser) home(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := b.principal(ctx)
	client, role, err := b.foundation.membership(ctx, p)
	if err != nil {
		if b.signedInCustomer(ctx) {
			if errors.Is(err, ErrDenied) {
				b.customerWorkspaces(w, r)
			} else {
				b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
			}
			return
		}
		// Opening the portal without a membership goes straight to the login;
		// signIn shows the unavailable page instead if the lookup itself failed.
		b.signIn(w, r)
		return
	}
	if role == "operator" {
		b.renderOperator(w, r, client)
		return
	}
	page := b.data(r, "home", client, nosurf.Token(r))
	page.ClientTasks = clientTaskNavigation{
		Area: "home", Current: "page", Requests: page.RequestsEnabled,
		Appointments: page.AppointmentsEnabled, Workspaces: b.customerWorkspacePicker(ctx),
	}
	page.Client, err = workspaceDisplayName(ctx, b.foundation.pool, client)
	if err != nil {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	// A name read or a display flag evaluation may complete after revocation.
	current, currentRole, err := b.foundation.membership(ctx, p)
	if err != nil || current != client || currentRole != role {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	b.renderClientHome(w, r, page, client)
}

// operator requires the current database role, never token groups or form fields.
func (b *browser) operator(w http.ResponseWriter, r *http.Request) {
	client, role, err := b.foundation.membership(r.Context(), b.principal(r.Context()))
	if err != nil || role != "operator" {
		b.render(w, r, 403, "error", "", "")
		return
	}
	b.renderOperator(w, r, client)
}

// browserMember preserves the common unauthenticated response before role checks.
func (b *browser) browserMember(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	client, role, err := b.foundation.membership(r.Context(), b.principal(r.Context()))
	if err != nil {
		b.render(w, r, 401, "error", "", "")
		return "", "", false
	}
	return client, role, true
}

// logout durably destroys the portal session.
// It then ends the upstream session and lands on the public website. That is a
// cross-origin step after a form POST, so a handoff page navigates instead.
func (b *browser) logout(w http.ResponseWriter, r *http.Request) {
	if err := b.sessions.Destroy(r.Context()); err != nil {
		b.render(w, r, 503, "unavailable", "", "")
		return
	}
	site := b.foundation.site
	if site == "" {
		site = b.origin
	}
	b.signOutHandoff(w, r, site+"/")
}

func (b *browser) signOutHandoff(w http.ResponseWriter, r *http.Request, target string) {
	d := b.data(r, "sign-out-handoff", "", "")
	d.BrokerURL = b.endSessionAddress(target)
	b.renderPortalPage(w, http.StatusOK, d)
}

type pageData struct {
	HostingNoticesEnabled, IssueReportsEnabled bool
	SignUpOffered                              bool // a refused visitor can ask for an account
	InboxReturnURL                             string

	ReviewPreferencesAvailable, RepositoriesAvailable                                                                                bool
	ReviewInvitationsOptedOut                                                                                                        bool
	RequestID                                                                                                                        string
	BrokerURL                                                                                                                        string
	SignInRequest                                                                                                                    string // the request a sign-in from this page returns to
	LanguageURL                                                                                                                      string
	RetryURL                                                                                                                         string
	UnsentTexts                                                                                                                      []string // what the visitor wrote in a form that was refused
	IdentityHost                                                                                                                     string
	InviteWorkspace                                                                                                                  string
	InviteEmail                                                                                                                      []contactFieldError // what was wrong with the address of a refused invitation
	Lang, Kind, Client, CSRF, Title, Intro, Action, Logout, Error, Unavailable, Back, Theme, System, Light, Dark, Operator, Boundary string
	RequestsEnabled                                                                                                                  bool
	AppointmentsEnabled, AppointmentsLimited                                                                                         bool
	UpcomingAppointments, PastAppointments                                                                                           []appointmentHistoryItem
	NextAppointment                                                                                                                  *appointmentHistoryItem
	AppointmentSlotDays                                                                                                              []appointmentSlotDay
	AppointmentHasSlots, AppointmentShowWeek                                                                                         bool
	AppointmentAvailabilityUnavailable                                                                                               bool
	AppointmentRetryURL                                                                                                              string
	AppointmentDate, AppointmentFirstDate, AppointmentLastDate                                                                       string
	AppointmentPreviousDay, AppointmentNextDay                                                                                       string
	AppointmentBookingEnabled                                                                                                        bool
	CalendarConflictsEnabled                                                                                                         bool
	TriageEnabled                                                                                                                    bool
	OperatorMenu                                                                                                                     bool
	Agents                                                                                                                           *agentActivity
	GlobalPause                                                                                                                      *workPause

	OperatorTasks                                                            []operatorTask
	Workspaces                                                               []customerWorkspaceChoice
	ClientTasks                                                              clientTaskNavigation
	NextOffer                                                                *homeOfferAction
	RecentRequests                                                           []homeRequestSummary
	CompanyAvailable, CompanyClient, CompanyOrderingEnabled, CompanyTestMode bool
}

type clientTaskNavigation struct {
	Area, Current                      string
	Requests, Appointments, Workspaces bool
	ChatBinding                        string
	Banners                            []announcementBanner
}

// clientTasks describes destinations on an authorized customer page. Every
// destination still performs its own capability and membership checks.
func (b *browser) clientTasks(ctx context.Context, area string) clientTaskNavigation {
	tasks := clientTaskNavigation{
		Area:         area,
		Current:      "page",
		Requests:     area == "requests" || b.foundation.requestsReady(ctx),
		Appointments: !inCompanyWorkspace(ctx) && (area == "appointments" || b.foundation.appointmentHistoryReady(ctx)),
		Workspaces:   b.customerWorkspacePicker(ctx),
	}
	b.chatNavigation(ctx, &tasks)
	return tasks
}

// render escapes all page data and exposes no broker tokens or raw store errors.
func (b *browser) render(w http.ResponseWriter, r *http.Request, status int, kind, client, token string) {
	kind = refusalKind(r, kind)
	// A browser may arrive without a session or after the store discarded an
	// expired one. Both can recover through the shared sign-in.
	if kind == "error" && (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
		(status == http.StatusUnauthorized || status == http.StatusForbidden) {
		switch {
		case !time.Now().Before(b.principal(r.Context()).expires) && !b.signedInCustomer(r.Context()):
			kind = "sign-in-required"
		case !b.agentView && !inCompanyWorkspace(r.Context()):
			// Signing in worked. A failed read can end here as well as missing access.
			kind = pageRefused
		}
	}
	b.renderPortalPage(w, status, b.data(r, kind, client, token))
}

func (b *browser) renderPortalPage(w http.ResponseWriter, status int, page pageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = b.templates().ExecuteTemplate(w, "portal.html", page)
}

// data shares the same localized, escaped layout with the private contact form.
func (b *browser) data(r *http.Request, kind, client, token string) pageData {
	d := pageData{Lang: language(r), Kind: kind, Client: client, CSRF: token, Title: "Your client portal", Intro: "A private space for your work with Devantler Tech.", Action: "Sign in", Logout: "Sign out", Error: "Sign-in could not be completed. The portal is invitation-only: try again with the account from your invitation, or contact Devantler Tech.", Unavailable: "The portal is unavailable. Please try again later.", Back: "Back to the website", Theme: "Appearance", System: "System", Light: "Light", Dark: "Dark", Operator: "Operator", Boundary: "Ordering and payments are not available yet."}
	if kind == "no-access" {
		if d.CSRF == "" {
			d.CSRF = nosurf.Token(r)
		}
		if b.foundation != nil {
			if endpoint, err := url.Parse(b.foundation.endSession); err == nil {
				d.IdentityHost = endpoint.Hostname()
			}
		}
	}
	if kind != "sign-out-handoff" && inCompanyWorkspace(r.Context()) {
		d.CompanyClient = true
		funded, _ := r.Context().Value(companyFundingContextKey{}).(bool)
		d.CompanyOrderingEnabled = funded && b.foundation.companyOrderIntakeReady(r.Context())
		d.CompanyTestMode = d.CompanyOrderingEnabled && b.foundation.companyStripeEnabled(r.Context())
		if d.CSRF == "" {
			d.CSRF = nosurf.Token(r)
		}
	}
	other, path := "da", r.URL.Path
	if d.Lang == "da" {
		other = "en"
	}
	// Recovery links must not GET a POST-only route or replay an OIDC callback.
	if kind == "error" || kind == "unavailable" || path == "/portal/logout" || path == "/portal/callback" {
		path = "/portal/sign-in"
	}
	if path == "/portal/contact/verify" {
		path = "/portal/contact"
	}
	if path == "/portal/sign-in/retry" {
		path = "/portal/sign-in"
	}
	if strings.HasPrefix(path, repositoriesPath+"/") && path != chooseRepositoryPath {
		path = repositoriesPath
	}
	if path == hostingNoticeRecipientPath {
		path = hostingNoticeInbox
	}
	if kind == "appointment-cancellation-error" {
		path = "/portal/appointments"
	}
	if kind == "appointment-booking-error" {
		path = "/portal/appointments/new"
	}
	if kind == "triage-invalid" || kind == "proposal-invalid" || kind == "proposal-conflict" ||
		kind == "sharing-invalid" || kind == "sharing-conflict" || kind == "project-delete-error" || kind == "project-edit-error" {
		path = operatorRequestInbox
	}
	if kind == "proposal-ordered" || kind == "pace-review-conflict" || kind == "delivery-window-unavailable" {
		path = operatorRequestInbox + "/" + r.PathValue("id")
	}
	if kind == "included-task-error" {
		path = "/portal/operator/requests/" + r.PathValue("id") + "/included-tasks"
	}
	if kind == "hosting-period-error" {
		path = "/portal/operator/requests/" + r.PathValue("id")
	}
	if kind == "project-code-unavailable" || kind == "project-code-limit" {
		path = "/portal/requests/" + r.PathValue("id")
	}
	if kind == "operator-action-error" || kind == "operator-workspace-billing-error" || kind == "operator-workspace-purge-error" ||
		kind == "operator-billing-contact-error" || kind == "operator-project-error" || kind == "operator-project-exists-error" || kind == "workspace-edit-error" {
		path = "/portal/operator/customers"
	}
	if kind == "operator-invitation-error" {
		path = "/portal/operator/invitations/new"
		if correction, wrong := emailCorrection("invite-email", submittedEmail(r.PostForm)); wrong {
			d.InviteEmail = []contactFieldError{correction}
		}
		if workspaces := r.PostForm["workspace"]; len(workspaces) == 1 && validCustomerWorkspace(workspaces[0]) {
			d.InviteWorkspace = workspaces[0]
		}
	}
	d.LanguageURL = b.visible(path) + "?lang=" + other
	if d.InviteWorkspace != "" {
		d.LanguageURL += "&workspace=" + url.QueryEscape(d.InviteWorkspace)
	}
	d.RequestsEnabled = kind == "home" && b.foundation.requestsReady(r.Context())
	d.AppointmentsEnabled = kind == "home" && !d.CompanyClient && b.foundation.appointmentHistoryReady(r.Context())
	switch kind {
	case "triage", "work-review", "included-tasks":
		d.CalendarConflictsEnabled = b.foundation.calendarConflictReviewReady(r.Context())
	}
	d.TriageEnabled = kind == "operator" && b.foundation.triageReady(r.Context())
	d.HostingNoticesEnabled = b.foundation.hostingNoticesReady(r.Context())
	d.IssueReportsEnabled = b.foundation.issueReportsReady(r.Context())
	d.SignUpOffered = (kind == "error" || kind == "no-access") && b.foundation.signUpReady(r.Context())
	if d.SignUpOffered {
		d.Error = "Sign-in could not be completed. Try again with the account you use for the portal, or contact Devantler Tech."
	}
	if d.Lang == "da" {
		d.Title = "Din kundeportal"
		d.Intro = "Et privat sted for dit samarbejde med Devantler Tech."
		d.Action = "Log ind"
		d.Logout = "Log ud"
		d.Error = "Login kunne ikke gennemføres. Portalen kræver en invitation: prøv igen med kontoen fra din invitation, eller kontakt Devantler Tech."
		if d.SignUpOffered {
			d.Error = "Login kunne ikke gennemføres. Prøv igen med den konto, du bruger til portalen, eller kontakt Devantler Tech."
		}
		d.Unavailable = "Portalen er ikke tilgængelig. Prøv igen senere."
		d.Back = "Tilbage til hjemmesiden"
		d.Theme = "Udseende"
		d.System = "System"
		d.Light = "Lys"
		d.Dark = "Mørk"
		d.Operator = "Operatør"
		d.Boundary = "Bestilling og betaling er endnu ikke tilgængelig."
	}
	if (kind == "home" || kind == "operator") && b.foundation.requestsReady(r.Context()) && b.foundation.orderReady(r.Context()) {
		// A placed order can still be paid while new ones are paused.
		switch {
		case b.foundation.orderIntakeReady(r.Context()):
			d.Boundary = ""
		case d.Lang == "da":
			d.Boundary = "Bestilling er sat på pause."
		default:
			d.Boundary = "New orders are paused."
		}
	}
	if kind == "appointment-cancellation-error" {
		d.Title, d.Intro = "Your appointments", ""
		if d.Lang == "da" {
			d.Title = "Dine aftaler"
		}
	}
	if kind == "appointment-booking-error" {
		d.Title, d.Intro = "Choose another time", ""
		if d.Lang == "da" {
			d.Title = "Vælg en anden tid"
		}
	}
	switch kind {
	case "sign-in-required", "operator-sign-in-required":
		d.Title, d.Intro = "Sign in to continue", ""
		if kind == "operator-sign-in-required" {
			d.Title = "Sign in to the operator portal"
		}
		if d.Lang == "da" {
			d.Title = "Log ind for at åbne siden"
		}
		for _, page := range []string{"/portal/requests/", "/portal/operator/requests/"} {
			if id, found := strings.CutPrefix(r.URL.Path, page); found {
				d.SignInRequest = signInRequest(id)
			}
		}
	case "sign-in-interrupted":
		d.Title, d.Intro = "Sign in again", ""
		d.Error = "Sign-in took too long or was interrupted. Please sign in again."
		if d.Lang == "da" {
			d.Title = "Log ind igen"
			d.Error = "Login tog for lang tid eller blev afbrudt. Log ind igen."
		}
	case "operator-access-denied":
		d.Title, d.Intro = "Operator access required", ""
		if d.Lang == "da" {
			d.Title = "Adgang for operatører"
		}
	case "operator-account-deletion-error":
		d.Title, d.Intro = "Account deletion unconfirmed", ""
		d.LanguageURL = b.visible(customerAccountsPath) + "?lang=" + other + "&view=" + pendingDeletionsView
		if d.Lang == "da" {
			d.Title = "Sletningen blev ikke bekræftet"
		}
	}
	b.refusalPage(&d, r, kind)
	if kind == "operator-invitation-error" {
		d.Title, d.Intro = "Invitation not sent", ""
		if d.Lang == "da" {
			d.Title = "Invitationen blev ikke sendt"
		}
	}
	return d
}

// LinkPublicSite names the public website's origin (https://host, no path), which
// a portal at the root of its own host links back to. Browser refuses such a
// portal without it, since "/" there is the portal itself.
func (s *Foundation) LinkPublicSite(origin string) error {
	u, err := url.Parse(origin)
	if s == nil || err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.Fragment != "" || u.String() != origin {
		return ErrDenied
	}
	s.site = origin
	return nil
}
