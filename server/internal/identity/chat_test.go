// cspell:words besked
package identity

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/mattermost"
)

type chatFixture struct {
	invite            bool
	bookings          []mattermost.Booking
	sent, provisioned []string
	afterRead         func()
}

func (c *chatFixture) Conversation(_ context.Context, w mattermost.Workspace) ([]mattermost.Message, error) {
	if c.afterRead != nil {
		c.afterRead()
	}
	return []mattermost.Message{{Invite: c.invite, Text: "reply for " + w.ID, Time: time.Now()}}, nil
}

func (c *chatFixture) Updates(context.Context, string) (mattermost.Page, error) {
	return mattermost.Page{Messages: []mattermost.Message{
		{ID: "news", Text: "Service <update>", Journal: "https://devantler.tech/blog/news/", Time: time.Now()},
		{ID: "notice", Text: "A second announcement", Time: time.Now()},
	}}, nil
}

func (c *chatFixture) Post(_ context.Context, w mattermost.Workspace, text string, _ mattermost.Event, allowed func() bool) error {
	if !allowed() {
		return ErrDenied
	}
	c.sent = append(c.sent, w.ID+":"+text)
	return nil
}

func (c *chatFixture) Ensure(_ context.Context, w mattermost.Workspace, allowed func() bool) (string, error) {
	if !allowed() {
		return "", ErrDenied
	}
	c.provisioned = append(c.provisioned, w.ID)
	return w.Key(), nil
}

func TestFloatingWorkspaceChat(t *testing.T) {
	b := newBrowserFixture(t)
	c := &chatFixture{invite: true}
	b.svc.chat = c
	triageSignIn(t, b, customerSubject, "spruce", "client")
	seedAppointmentWorkspaces(t, b.pool, "spruce", "birch")
	if strings.Contains(mustPage(t, b, "/portal/"), "support-launcher") {
		t.Fatal("chat launcher rendered with chat disabled")
	}
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-chat"}, []any{true, true})
	status, home, h := b.request("GET", "/portal/?lang=da", nil, "")
	if status != 200 || strings.Count(home, "support-launcher") != 1 || !strings.Contains(home, "Chat med Nikolai") ||
		!strings.Contains(h.Get("Content-Security-Policy"), "connect-src 'self'") || strings.Contains(home, "reply for") ||
		strings.Contains(home, "data-answer") || strings.Contains(home, "support-chat?") {
		t.Fatal("expected a single human chat launcher without preloaded history")
	}
	fields := workNativeForm(t, home, "chat")
	binding := fields.Get("binding")
	if len(binding) != 64 || !strings.Contains(home, `data-workspace="`+binding+`"`) {
		t.Fatal("missing workspace comparison value")
	}
	if strings.Contains(mustPage(t, b, chatPath), "support-launcher") {
		t.Fatal("the full-page fallback rendered a second chat")
	}
	panel := func(data url.Values, want int) string {
		t.Helper()
		method := http.MethodGet
		if data != nil {
			method = http.MethodPost
		}
		req, err := http.NewRequest(method, b.site.URL+chatPath+"?lang=da", strings.NewReader(data.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Chat-Workspace", binding)
		req.Header.Set("Origin", b.site.URL)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := b.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != want || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("panel returned %d, want %d", res.StatusCode, want)
		}
		return string(body)
	}
	if log := panel(nil, 200); !strings.Contains(log, "reply for spruce") || !strings.Contains(log, "Svar for at aftale") ||
		strings.Contains(log, "csrf_token") || strings.Contains(log, "support-launcher") {
		t.Fatal("expected only the current workspace log and call invitation")
	}
	fields.Set("message", "Could we call?")
	panel(fields, 204)
	if len(c.sent) != 1 || c.sent[0] != "spruce:Could we call?" {
		t.Fatal("panel and full page must use the same channel")
	}
	triageSignIn(t, b, "other-customer", "birch", "client")
	if log := panel(nil, 409); strings.Contains(log, "reply for") {
		t.Fatal("stale panel received a new workspace's conversation")
	}
	fields.Set("csrf_token", workNativeForm(t, mustPage(t, b, chatPath), "chat").Get("csrf_token"))
	panel(fields, 409)
	if len(c.sent) != 1 {
		t.Fatal("stale panel delivered a message")
	}
}

func TestWorkspaceChat(t *testing.T) {
	b := newBrowserFixture(t)
	chat := &chatFixture{}
	b.svc.chat = chat
	sender := mailFixture(t, b)
	verified := true
	b.svc.customers = &managementDirectory{profiles: func(ids []string) map[string]customeridentity.Profile {
		return map[string]customeridentity.Profile{ids[0]: {Email: "reader\x40example.test", EmailVerified: verified}}
	}}
	triageSignIn(t, b, customerSubject, "spruce", "client")
	if status, _, _ := b.request(http.MethodGet, chatPath, nil, ""); status != 404 {
		t.Fatalf("off: %d", status)
	}
	flags := []string{"portal-identity", "portal-chat", "portal-announcement-mail"}
	setFixturePortalFlags(t, b, flags, []any{true, true, true})
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_workspaces(id) VALUES ('spruce'),('birch') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if !b.svc.syncChat(t.Context()) || len(chat.provisioned) != 1 || chat.provisioned[0] != "spruce" {
		t.Fatal("unexpected provisioning")
	}
	home := mustPage(t, b, "/portal/?lang=en")
	if !strings.Contains(home, "Service &lt;update&gt;") || !strings.Contains(home, "/portal/chat?lang=en") {
		t.Fatal("missing home announcement")
	}
	page := mustPage(t, b, chatPath+"?lang=da")
	if !strings.Contains(page, "reply for spruce") || !strings.Contains(page, "Send besked") || strings.Contains(page, "<update>") {
		t.Fatal("wrong workspace, language or escaping")
	}
	send := workNativeForm(t, page, "chat")
	send.Set("message", "Hello")
	if status, _, _ := b.request(http.MethodPost, chatPath, send, b.site.URL); status != 303 || len(chat.sent) != 1 || chat.sent[0] != "spruce:Hello" {
		t.Fatalf("send: %d", status)
	}
	archive := mustPage(t, b, announcementsPath)
	if !strings.Contains(archive, "https://devantler.tech/blog/news/") || strings.Contains(archive, "reply for") || strings.Contains(archive, "data-dismiss") || !strings.Contains(home, "data-dismiss") || !strings.Contains(home, "/portal/announcements?lang=en#post-news") {
		t.Fatal("missing announcement banners or archive")
	}
	forward := workNativeForm(t, archive, "announcements/forward")
	forward.Set("to", "another\x40example.test")
	forward.Set("message", "untrusted")
	const forwardPath = announcementsPath + "/forward"
	const confirmation = announcementsPath + "?lang=en&forwarded=1"
	if status, _, headers := b.request(http.MethodPost, forwardPath, forward, b.site.URL); status != http.StatusSeeOther || headers.Get("Location") != confirmation {
		t.Fatalf("forward: status %d, Location %q", status, headers.Get("Location"))
	}
	sent := sender.messages()
	if len(sent) != 1 || sent[0].To != "reader\x40example.test" || !strings.HasPrefix(sent[0].Body, "Service <update>") {
		t.Fatal("wrong announcement or recipient")
	}
	if status, _, headers := b.request(http.MethodPost, forwardPath, forward, b.site.URL); status != http.StatusSeeOther || headers.Get("Location") != confirmation {
		t.Fatalf("repeat forward: status %d, Location %q", status, headers.Get("Location"))
	}
	if len(sender.messages()) != 1 {
		t.Fatal("double submit sent an extra copy")
	}
	verified = false
	b.request(http.MethodPost, forwardPath, forward, b.site.URL)
	verified = true
	forward.Set("announcement", "another")
	b.request(http.MethodPost, forwardPath, forward, b.site.URL)
	setFixturePortalFlags(t, b, flags, []any{true, true, false})
	forward.Set("announcement", "news")
	b.request(http.MethodPost, forwardPath, forward, b.site.URL)
	if len(sender.messages()) != 1 {
		t.Fatal("mailed with no valid announcement, gate or verified address")
	}

	setFixturePortalFlags(t, b, flags, []any{true, true, true})
	if err := b.svc.EnableMail(&unconfirmedMailer{}); err != nil {
		t.Fatal(err)
	}
	forward.Set("announcement", "notice")
	for attempt := 1; attempt <= 2; attempt++ {
		status, _, headers := b.request(http.MethodPost, forwardPath, forward, b.site.URL)
		if status != http.StatusServiceUnavailable || headers.Get("Location") != "" {
			t.Fatalf("unconfirmed forward attempt %d: status %d, Location %q", attempt, status, headers.Get("Location"))
		}
	}

	triageSignIn(t, b, "chat-operator", "office", "operator")
	if status, _, _ := b.request(http.MethodGet, chatPath, nil, ""); status == 200 {
		t.Fatal("operator opened a customer chat")
	}
	triageSignIn(t, b, "another", "birch", "client")
	other := mustPage(t, b, chatPath)
	if strings.Contains(other, "spruce") || !strings.Contains(other, "reply for birch") {
		t.Fatal("workspace leak")
	}
	send.Set("csrf_token", workNativeForm(t, other, "chat").Get("csrf_token"))
	if status, _, _ := b.request(http.MethodPost, chatPath, send, b.site.URL); status != 409 || len(chat.sent) != 1 {
		t.Fatal("stale workspace form was not refused")
	}
	chat.afterRead = func() {
		_, err := b.pool.Exec(t.Context(), `UPDATE portal_memberships SET revoked=true WHERE client_id='birch'`)
		if err != nil {
			t.Error(err)
		}
	}
	if status, body, _ := b.request(http.MethodGet, chatPath, nil, ""); status != 403 || strings.Contains(body, "reply for birch") {
		t.Fatal("released messages after revocation")
	}
}

func (c *chatFixture) Notify(_ context.Context, _ mattermost.Workspace, m mattermost.Booking, allowed func() bool) error {
	if !allowed() {
		return ErrDenied
	}
	c.bookings = append(c.bookings, m)
	return nil
}

func TestChatBookingDelivery(t *testing.T) {
	b := newBrowserFixture(t)
	const client = "call-workspace"
	triageSignIn(t, b, customerSubject, client, "client")
	chat := &chatFixture{}
	b.svc.chat = chat
	seedAppointmentWorkspaces(t, b.pool, client)
	start, policy := appointmentHoldFixture(t)
	addHistoryIntroduction(t, b, policy, client, start, true)
	addHistoryIntroduction(t, b, policy, client, start.Add(time.Hour), false)
	flags := []string{"portal-identity", "portal-chat", "portal-appointment-history", "portal-chat-bookings"}
	setFixturePortalFlags(t, b, flags, []any{true, true, true, false})
	if err := b.svc.syncChatBookings(t.Context()); err != nil || len(chat.bookings) != 0 {
		t.Fatal("closed gate delivered bookings")
	}
	setFixturePortalFlags(t, b, flags, []any{true, true, true, true})
	if err := b.svc.syncChatBookings(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(chat.bookings) != 2 || !strings.Contains(chat.bookings[0].Text, "Cancelled") || !strings.Contains(chat.bookings[1].Text, "Confirmed") || chat.bookings[0].Key == chat.bookings[1].Key {
		t.Fatal("booking state or key mismatch")
	}
	if !strings.Contains(mustPage(t, b, "/portal/appointments"), "Arrange a call in chat") || !strings.Contains(mustPage(t, b, chatPath+"?call=1"), "like to arrange a call") {
		t.Fatal("no booking conversation path")
	}
}

func TestChatInvitationToCalendarAndCancellation(t *testing.T) {
	b, start, _ := introductionBrowserFixture(t)
	chat := &chatFixture{invite: true}
	b.svc.chat = chat
	flags := []string{"portal-identity", "portal-chat", "portal-appointment-history", "portal-appointment-booking", "portal-chat-bookings", "portal-appointment-cancellation"}
	setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, true})
	if page := mustPage(t, b, chatPath); !strings.Contains(page, "Choose a time for a free 30-minute call") || !strings.Contains(page, introductionPickerPath) {
		t.Fatal("missing call invitation")
	}
	bookFixtureIntroduction(t, b, start)
	if err := b.svc.syncChatBookings(t.Context()); err != nil || len(chat.bookings) != 1 || !strings.Contains(chat.bookings[0].Text, "Calendar confirmation pending") {
		t.Fatal("pending calendar booking was not identified", err)
	}
	if page := mustPage(t, b, chatPath); strings.Contains(page, introductionPickerPath) || !strings.Contains(page, "Reply to arrange a call") {
		t.Fatal("offered a second free introduction")
	}
	form := workNativeForm(t, mustPage(t, b, "/portal/appointments"), "appointments/cancel")
	if status, _, _ := b.request(http.MethodPost, introductionCancellationPath, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatal("cancellation", status)
	}
	if err := b.svc.syncChatBookings(t.Context()); err != nil || len(chat.bookings) != 2 || !strings.Contains(chat.bookings[1].Text, "Cancelled") {
		t.Fatal("cancellation was not identified", err)
	}
}
