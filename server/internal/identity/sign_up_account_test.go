package identity

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

const signUpPasswordPage = "https://accounts.example.test/ui/login/user/invite?code="

// signUpDirectory keeps accounts by address, like the sign-in service.
type signUpDirectory struct {
	auditNameDirectory
	accounts       map[string]string
	finished       bool // The account has a password.
	closed, broken bool
	pages          int
	busy           atomic.Bool
	mu             sync.Mutex
}

func (d *signUpDirectory) SignUpUser(_ context.Context, _, _, email, _ string, allowed func() bool) (string, bool, error) {
	if !allowed() || !d.busy.CompareAndSwap(false, true) {
		return "", false, errors.New("switched off, or asked for the same address twice at a time")
	}
	defer d.busy.Store(false)
	d.mu.Lock()
	defer d.mu.Unlock()
	email = strings.ToLower(email)
	if d.accounts[email] == "" {
		d.accounts[email] = "signed-up-" + strconv.Itoa(len(d.accounts)+1)
	}
	return d.accounts[email], !d.closed, nil
}

func (d *signUpDirectory) PasswordPage(_ context.Context, _, _ string, allowed func() bool) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.broken || !allowed() {
		return "", errors.New("the directory is away")
	}
	if d.finished {
		return "", nil
	}
	d.pages++
	return signUpPasswordPage + strconv.Itoa(d.pages), nil
}

func signUpSubject(id string) string {
	return customeridentity.DexSubject(id, customeridentity.ZitadelConnectorID)
}

// signUpConfirmation asks for an account and returns the form behind the emailed link.
func signUpConfirmation(t *testing.T, b *browserFixture) url.Values {
	t.Helper()
	askForAccount(t, b, "en", signUpAddress)
	path, code := signUpLink(t, deliverFixtureMail(t, b, &fakeMailer{})[0].Body)
	return url.Values{"csrf_token": {b.csrf(path)}, "lang": {"en"}, "code": {code}}
}

func confirmSignUp(t *testing.T, b *browserFixture, form url.Values, state string) string {
	t.Helper()
	status, page, _ := b.request(http.MethodPost, signUpConfirmPath, form, b.site.URL)
	if status != http.StatusOK || !strings.Contains(page, signUpTitles[state][0]) {
		t.Fatalf("the page does not say %q: %d", state, status)
	}
	return page
}

// signedUpWorkspaces counts workspaces that a customer opened, with their invitation.
func signedUpWorkspaces(t *testing.T, b *browserFixture) (workspaces, invitations int) {
	t.Helper()
	if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_workspace_settings
 WHERE signed_up_at BETWEEN clock_timestamp()-interval '1 minute' AND clock_timestamp()),(SELECT count(*) FROM portal_invitations)`).Scan(&workspaces, &invitations); err != nil {
		t.Fatal(err)
	}
	return workspaces, invitations
}

func requireSignedUpWorkspaces(t *testing.T, b *browserFixture, want int) {
	t.Helper()
	if workspaces, invitations := signedUpWorkspaces(t, b); workspaces != want || invitations != want {
		t.Fatalf("%d workspaces and %d invitations, want %d of each", workspaces, invitations, want)
	}
}

func TestSignUpOpensOneAccountWithAnEmptyWorkspace(t *testing.T) {
	b := signUpFixture(t, noAccounts)
	directory := b.svc.customers.(*signUpDirectory)
	form := signUpConfirmation(t, b)
	if len(directory.accounts) != 0 {
		t.Fatal("opening the link made an account")
	}
	for press := 1; press <= 2; press++ {
		if page := confirmSignUp(t, b, form, "ready"); !strings.Contains(page, `href="`+signUpPasswordPage+strconv.Itoa(press)+`"`) {
			t.Fatal("the page does not open the choice of a password")
		}
		requireSignedUpWorkspaces(t, b, 1)
	}
	if len(directory.accounts) != 1 {
		t.Fatalf("%d accounts", len(directory.accounts))
	}

	// The first sign-in opens the workspace, also after sign-up is switched off.
	setFixturePortalFlags(t, b, []string{"portal-identity"}, []any{true})
	subject := signUpSubject(directory.accounts[signUpAddress])
	b.as(subject)
	b.finish(b.start())
	b.requireClientWorkspace("Ada Example")
	if b.memberships(subject, "client") != 1 {
		t.Error("the customer should have one workspace")
	}
	b.finish(b.start())
	if status, _, _ := b.request(http.MethodPost, signUpConfirmPath, form, b.site.URL); status != http.StatusNotFound {
		t.Errorf("sign-up is off, but the link still works: %d", status)
	}
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-sign-up"}, []any{true, true})
	b.signOut()
	directory.finished = true
	form.Set("csrf_token", b.csrf(signUpPath))
	if page := confirmSignUp(t, b, form, "known"); !strings.Contains(page, `href="/portal/sign-in?lang=en"`) {
		t.Error("a customer who is ready can't get to sign-in")
	}
	if b.memberships(subject, "client") != 1 {
		t.Error("the customer got another workspace")
	}
}

func TestSignUpFinishesWhatAnEarlierAttemptLeft(t *testing.T) {
	b := signUpFixture(t, noAccounts)
	directory := b.svc.customers.(*signUpDirectory)
	form := signUpConfirmation(t, b)
	// The account was made, but nothing after it.
	directory.accounts[signUpAddress] = "half-made"
	directory.broken = true
	status, page, _ := b.request(http.MethodPost, signUpConfirmPath, form, b.site.URL)
	if status != http.StatusServiceUnavailable || hostingFormField(t, page, "code") != form.Get("code") {
		t.Fatalf("the customer can't try again: %d", status)
	}
	directory.broken = false
	confirmSignUp(t, b, form, "ready")
	requireSignedUpWorkspaces(t, b, 1)
	if len(directory.accounts) != 1 {
		t.Error("the retry made another account")
	}
}

func TestSignUpsAtTheSameTimeShareOneWorkspace(t *testing.T) {
	b := signUpFixture(t, noAccounts)
	var group sync.WaitGroup
	failures := make(chan error, 4)
	for _, email := range []string{signUpAddress, "ADA@example.test", signUpAddress, "Ada@Example.test"} {
		group.Go(func() {
			page, err := b.svc.openSignUp(t.Context(), signUpForm{FirstName: "Ada", LastName: "Example", Email: email, Lang: "en"})
			if err == nil && page == "" {
				err = errors.New("no page for the password")
			}
			failures <- err
		})
	}
	group.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Error(err)
		}
	}
	requireSignedUpWorkspaces(t, b, 1)
}

func TestSignUpGivesACustomerNoSecondWorkspace(t *testing.T) {
	b := signUpFixture(t, noAccounts)
	directory := b.svc.customers.(*signUpDirectory)
	directory.accounts[signUpAddress], directory.finished = "customer-42", true
	b.invite(signUpSubject("customer-42"), "client-a", "client")
	form := signUpConfirmation(t, b)
	confirmSignUp(t, b, form, "known")
	if workspaces, invitations := signedUpWorkspaces(t, b); workspaces != 0 || invitations != 1 {
		t.Errorf("an invited customer got %d workspaces and has %d invitations", workspaces, invitations)
	}
	// Access that was removed again doesn't open a new workspace either.
	fixtureExec(t, b.pool, `DELETE FROM portal_invitations`)
	fixtureExec(t, b.pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES($1,$2,'client-a','client')`, b.f.issuer, signUpSubject("customer-42"))
	fixtureExec(t, b.pool, `DELETE FROM portal_memberships WHERE subject=$1`, signUpSubject("customer-42"))
	confirmSignUp(t, b, form, "known")
	requireSignedUpWorkspaces(t, b, 0)
	// A deactivated account stays closed.
	directory.accounts[signUpAddress], directory.closed = "customer-43", true
	confirmSignUp(t, b, form, "known")
	requireSignedUpWorkspaces(t, b, 0)
}

func TestSignUpNeverOpensAnotherWorkspace(t *testing.T) {
	b := signUpFixture(t, noAccounts)
	fixtureExec(t, b.pool, `INSERT INTO portal_workspaces(id) VALUES('created')`)
	b.invite("someone-invited", "invited", "client")
	fixtureExec(t, b.pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES($1,'someone','joined','client')`, b.f.issuer)
	subject := signUpSubject("stranger")
	for _, workspace := range []string{"created", "invited", "joined", operatorWorkspace, previewWorkspace, ""} {
		if err := b.svc.openSignUpWorkspace(t.Context(), b.pool.Begin, subject, workspace, "Ada Example"); !errors.Is(err, ErrDenied) {
			t.Errorf("%q: %v", workspace, err)
		}
	}
	if workspaces, invitations := signedUpWorkspaces(t, b); workspaces != 0 || invitations != 1 {
		t.Errorf("a stranger got access: %d workspaces, %d invitations", workspaces, invitations)
	}
	if err := b.svc.openSignUpWorkspace(t.Context(), b.pool.Begin, subject, "ws-new", strings.Repeat("Å", 100)+" "+strings.Repeat("x", 100)); err != nil {
		t.Errorf("a long name is refused: %v", err)
	}
}
