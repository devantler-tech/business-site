package identity

// cspell:words projektarkiv

import (
	"bytes"
	"context"
	"errors"
	"net/http"

	"github.com/devantler-tech/business-site/server/internal/projectcode"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"
)

const hostingIntakePath = "/portal/requests/hosting-intake"

// Leave room for the native form headers and controls as well as a full archive.
const hostingIntakeFormLimit = projectcode.IntakeUpload + 4096

type hostingIntakePage struct {
	pageData
	Path    string
	Problem string
	Files   []string
	Checked bool
}

func (s *Foundation) hostingIntakeReady(ctx context.Context) bool {
	if !s.requestsReady(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-hosting-intake", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

type hostingIntakeSessionKey struct{}

type hostingIntakeSession struct {
	snapshot durableResponseSnapshot
	client   string
}

func (b *browser) hostingIntakeSession(r *http.Request) (hostingIntakeSession, bool) {
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if b.agentView || !current {
		return hostingIntakeSession{}, false
	}
	client, err := b.foundation.requestClient(ctx, snapshot.original.principal)
	return hostingIntakeSession{snapshot: snapshot, client: client}, err == nil
}

// Parse after loading the customer session and before the shared form-token check.
// A zero file memory allowance keeps the uploaded archive in private temporary storage.
func (b *browser) withHostingIntakeUpload(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != hostingIntakePath {
			next.ServeHTTP(w, r)
			return
		}
		if !b.foundation.hostingIntakeReady(r.Context()) {
			http.NotFound(w, r)
			return
		}
		session, ok := b.hostingIntakeSession(r)
		if !ok {
			b.render(w, r, http.StatusForbidden, "error", "", "")
			return
		}
		if err := r.ParseMultipartForm(0); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				http.Error(w, hostingIntakeProblem(language(r), projectcode.IntakeTooLarge), http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, hostingIntakeProblem(language(r), ""), http.StatusBadRequest)
			return
		}
		defer func() { _ = r.MultipartForm.RemoveAll() }()
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), hostingIntakeSessionKey{}, session)))
	})
}

func (b *browser) showHostingIntake(w http.ResponseWriter, r *http.Request) {
	session, ok := b.hostingIntakeSession(r)
	if !ok {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	b.renderHostingIntake(w, r, session, http.StatusOK, "", nil)
}

func (b *browser) checkHostingIntake(w http.ResponseWriter, r *http.Request) {
	session, ok := r.Context().Value(hostingIntakeSessionKey{}).(hostingIntakeSession)
	if !ok {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	status, reason, files := checkHostingArchive(r)
	if err := r.MultipartForm.RemoveAll(); err != nil {
		status, reason, files = http.StatusServiceUnavailable, "", nil
	}
	b.renderHostingIntake(w, r, session, status, reason, files)
}

func checkHostingArchive(r *http.Request) (int, projectcode.IntakeReason, []string) {
	if r.MultipartForm == nil || !singleFormFields(r, "csrf_token", "lang") {
		return http.StatusBadRequest, "", nil
	}
	files := r.MultipartForm.File["archive"]
	if len(r.MultipartForm.File) != 1 || len(files) != 1 {
		return http.StatusBadRequest, "", nil
	}
	header := files[0]
	if header.Size > projectcode.IntakeUpload {
		return http.StatusRequestEntityTooLarge, projectcode.IntakeTooLarge, nil
	}
	archive, err := header.Open()
	if err != nil {
		return http.StatusServiceUnavailable, "", nil
	}
	_, err = projectcode.CheckIntake(r.Context(), archive, header.Size)
	if archive.Close() != nil {
		return http.StatusServiceUnavailable, "", nil
	}
	var refusal *projectcode.IntakeRefusal
	switch {
	case err == nil:
		return http.StatusOK, "", nil
	case errors.As(err, &refusal):
		var privateFiles []string
		if refusal.Reason == projectcode.IntakeKeys {
			privateFiles = refusal.Files
		}
		return http.StatusUnprocessableEntity, refusal.Reason, privateFiles
	default:
		return http.StatusServiceUnavailable, "", nil
	}
}

func (b *browser) renderHostingIntake(w http.ResponseWriter, r *http.Request, session hostingIntakeSession, status int, reason projectcode.IntakeReason, files []string) {
	if !b.foundation.hostingIntakeReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	if status == http.StatusServiceUnavailable {
		b.render(w, r, status, "unavailable", "", "")
		return
	}
	page := b.hostingIntakeFrame(r, nosurf.Token(r))
	page.Files = files
	page.Checked = r.Method == http.MethodPost && status == http.StatusOK
	page.ClientTasks = b.clientTasks(r.Context(), "requests")
	if status >= http.StatusBadRequest {
		page.Problem = hostingIntakeProblem(page.Lang, reason)
	}
	b.writeHostingIntake(w, r, session, status, "hosting-intake.html", page)
}

// writeHostingIntake answers only while the setting is on and the session is current.
func (b *browser) writeHostingIntake(w http.ResponseWriter, r *http.Request, session hostingIntakeSession, status int, name string, page any) {
	if !b.foundation.hostingIntakeReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	var body bytes.Buffer
	if b.templates().ExecuteTemplate(&body, name, page) != nil {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	if !b.foundation.hostingIntakeReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	b.writeRequestDocument(w, r, status, &body, session.snapshot, session.client)
}

func (b *browser) hostingIntakeFrame(r *http.Request, token string) hostingIntakePage {
	page := hostingIntakePage{pageData: b.data(r, "hosting-intake", "", token)}
	path := b.visible(hostingIntakePath)
	page.Path = path + "?lang=" + page.Lang
	page.Title = page.Words("Check a project archive", "Tjek et projektarkiv")
	page.LanguageURL = path + "?lang=" + page.Words("da", "en")
	return page
}
