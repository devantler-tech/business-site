// cspell:words meddelelse meddelelser

package identity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/mattermost"
	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"
)

const chatPath = "/portal/chat"
const announcementsPath = "/portal/announcements"

type workspaceChat interface {
	Conversation(context.Context, mattermost.Workspace) ([]mattermost.Message, error)
	Updates(context.Context, string) (mattermost.Page, error)
	Post(context.Context, mattermost.Workspace, string, mattermost.Event, func() bool) error
	Ensure(context.Context, mattermost.Workspace, func() bool) (string, error)
	Notify(context.Context, mattermost.Workspace, mattermost.Booking, func() bool) error
}

// LinkChat installs the server-side client before serving any requests.
func (s *Foundation) LinkChat(c *mattermost.Client) {
	if c != nil {
		s.chat = c
		if agent := c.Agent(); agent != "" {
			s.chatClassify = newChatAgent(agent).classify
		}
		s.chatWake = make(chan chatTurn, 32)
	}
}

func (s *Foundation) chatReady(ctx context.Context) bool {
	if s.chat == nil || !s.ready(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-chat", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

func (s *Foundation) announcementMailReady(ctx context.Context) bool {
	if s.sender() == nil || s.customers == nil || !s.chatReady(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-announcement-mail", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

// Use the same set for background provisioning and for customer actions.
// A closed workspace cannot be reopened by a surviving browser cookie.
const chatWorkspaces = `SELECT w.id,coalesce(s.display_name,w.id) AS workspace_name,w.created_at
 FROM portal_workspaces w LEFT JOIN portal_workspace_settings s ON s.workspace_id=w.id
 WHERE s.closed_at IS NULL AND w.id NOT IN ($1,$2)
 AND NOT EXISTS (SELECT 1 FROM portal_memberships WHERE client_id=w.id AND role='operator')
 AND EXISTS (SELECT 1 FROM portal_memberships WHERE client_id=w.id AND issuer=$3 AND role='client' AND NOT revoked)`

func (s *Foundation) chatWorkspace(ctx context.Context, id string) (mattermost.Workspace, error) {
	var w mattermost.Workspace
	err := s.pool.QueryRow(ctx, chatWorkspaces+" AND w.id=$4", operatorWorkspace, previewWorkspace, s.broker.issuer, id).Scan(&w.ID, &w.Label, &w.Created)
	return w, err
}

// RunChat includes pre-existing workspaces and lets staff start a conversation.
// Provisioning frees the workspace query before contacting Mattermost.
func (s *Foundation) RunChat(ctx context.Context, interval time.Duration) {
	if s.chat == nil {
		return
	}
	tick := time.NewTicker(interval)
	bookings := time.NewTicker(30 * time.Second)
	defer bookings.Stop()
	defer tick.Stop()
	provision := true
	for {
		if provision && s.chatReady(ctx) && !s.syncChat(ctx) && ctx.Err() == nil {
			slog.Warn("portal: chat provisioning incomplete")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			provision = true
		case <-bookings.C:
			provision = false
			if err := s.syncChatBookings(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("portal: chat booking delivery incomplete")
			}
			continue
		}
	}
}

func (s *Foundation) syncChat(ctx context.Context) bool {
	rows, err := s.pool.Query(ctx, chatWorkspaces, operatorWorkspace, previewWorkspace, s.broker.issuer)
	if err != nil {
		return false
	}
	workspaces, err := pgx.CollectRows(rows, pgx.RowToStructByPos[mattermost.Workspace])
	if err != nil {
		return false
	}
	complete := true
	for _, w := range workspaces {
		if !s.chatReady(ctx) {
			return false
		}
		_, err = s.chat.Ensure(ctx, w, func() bool {
			current, err := s.chatWorkspace(ctx, w.ID)
			return err == nil && current.Key() == w.Key() && s.chatReady(ctx)
		})
		if err != nil {
			complete = false
		}
	}
	return complete
}

type announcementBanner struct{ ID, Text, Dismiss string }

// A stale tab must never read or write the next workspace's conversation. This
// comparison value changes on re-enrolment and doesn't expose the channel name.
func chatBinding(p Principal, workspace mattermost.Workspace) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte("chat\n"+p.membershipIncarnation+"\n"+workspace.Key())))
}

func (b *browser) chatNavigation(ctx context.Context, tasks *clientTaskNavigation) {
	s := b.foundation
	if b.agentView || inCompanyWorkspace(ctx) || !s.chatReady(ctx) {
		return
	}
	p := b.principal(ctx)
	id, role, err := s.membership(ctx, p)
	if err != nil || role != "client" || !validCustomerWorkspace(id) {
		return
	}
	workspace, err := s.chatWorkspace(ctx, id)
	if err != nil {
		return
	}
	tasks.ChatBinding = chatBinding(p, workspace)
	if tasks.Area == "announcements" {
		return
	}
	short, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	page, err := s.chat.Updates(short, "")
	if err != nil || !s.chatReady(ctx) {
		return
	}
	for _, m := range page.Messages[:min(3, len(page.Messages))] {
		// Dismissals are local to this reader, workspace and edition of the post.
		key := sha256.Sum256([]byte(p.membershipIncarnation + "\n" + id + "\n" + m.ID + "\n" + m.Text + "\n" + m.Journal))
		tasks.Banners = append(tasks.Banners, announcementBanner{m.ID, m.Text, fmt.Sprintf("%x", key[:16])})
	}
}

type chatView struct {
	Nonce, Offer, Active string
	Thinking             bool
	SendFailed           bool
	Draft                string
	pageData
	Binding                                                    string
	Messages, Announcements                                    []mattermost.Message
	Before, Older                                              string
	ChatUnavailable, UpdatesUnavailable, CanForward, Forwarded bool
}

func (b *browser) chatPage(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, snapshot, ok := b.captureWorkResponse(r)
	defer cancel()
	s := b.foundation
	p := b.principal(ctx)
	id, role, err := s.membership(ctx, p)
	if !ok || err != nil || role != "client" || !validCustomerWorkspace(id) || b.agentView || inCompanyWorkspace(ctx) || !s.chatReady(ctx) {
		b.render(w, r, 403, "error", "", "")
		return
	}
	workspace, err := s.chatWorkspace(ctx, id)
	if err != nil {
		b.render(w, r, 403, "error", "", "")
		return
	}
	allowed := func() bool {
		if !s.chatReady(ctx) {
			return false
		}
		current, err := s.chatWorkspace(ctx, id)
		return err == nil && current.Key() == workspace.Key() && b.durableSnapshotAllowed(ctx, snapshot, id, "client", s.pool)
	}
	if !allowed() {
		b.render(w, r, 403, "error", "", "")
		return
	}
	kind := "chat"
	if r.URL.Path != chatPath {
		kind = "announcements"
	}
	binding := chatBinding(p, workspace)
	header := r.Header.Values("X-Chat-Workspace")
	panel := len(header) > 0
	if panel && (kind != "chat" || len(header) != 1 || header[0] != binding) {
		w.WriteHeader(http.StatusConflict)
		return
	}
	page := chatView{pageData: b.data(r, kind, workspace.Label, nosurf.Token(r)), Binding: binding}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		// Reject a form left open across a workspace switch. The submitted
		// binding is only a comparison, never a selector.
		if r.ParseForm() != nil || len(r.PostForm["binding"]) != 1 || r.PostForm.Get("binding") != binding {
			b.render(w, r, 409, "error", "", "")
			return
		}
		target := chatPath + "?lang=" + language(r)
		if r.URL.Path == announcementsPath+"/forward" {
			before := r.PostForm.Get("before")
			if len(r.PostForm["announcement"]) != 1 || !s.forwardAnnouncement(ctx, p, r.PostForm.Get("announcement"), before, language(r), allowed) {
				b.render(w, r, 503, "unavailable", "", "")
				return
			}
			target = announcementsPath + "?lang=" + language(r) + "&forwarded=1"
			if before != "" {
				target += "&before=" + before
			}
		} else if s.submitChat(ctx, workspace, binding, language(r), r.PostForm, allowed) != nil {
			page.SendFailed = true
			page.Draft = r.PostForm.Get("message")
			status = http.StatusServiceUnavailable
		}
		if panel {
			if page.SendFailed {
				w.WriteHeader(http.StatusServiceUnavailable)
			} else {
				w.WriteHeader(http.StatusNoContent)
			}
			return
		}
		if !page.SendFailed {
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
	}
	view := "chat.html"
	if panel {
		// Reuse the full-page log, without fetching announcements or rendering the portal shell.
		view = "chat-log"
	} else {
		page.ClientTasks = b.clientTasks(ctx, kind)
	}
	showBookings := false
	if kind == "announcements" {
		page.Title = page.Words("Announcements", "Meddelelser")
		page.CanForward = s.announcementMailReady(ctx)
		page.Forwarded = page.CanForward && r.URL.Query().Get("forwarded") == "1"
		page.Before = r.URL.Query().Get("before")
		updates, err := s.chat.Updates(ctx, page.Before)
		page.UpdatesUnavailable = err != nil
		page.Announcements, page.Older = updates.Messages, updates.Next
	} else {
		page.Title = page.Words("Workspace chat", "Chat i arbejdsområdet")
		page.Messages, err = s.chat.Conversation(ctx, workspace)
		page.ChatUnavailable = err != nil
		page.Nonce = secret()
		state, messages := replayChat(page.Messages, time.Now())
		page.Messages = messages
		if state.actor == binding && s.chatAIReady(ctx) {
			page.Offer, page.Active, page.Thinking = state.offer, state.active, state.pending
		}
		showBookings = s.chatBookingsReady(ctx)
		if !showBookings {
			page.Messages = slices.DeleteFunc(page.Messages, func(m mattermost.Message) bool { return m.Booking != "" })
		}
		if r.Method == http.MethodGet && r.URL.Query().Get("call") == "1" {
			page.Draft = page.Words("I’d like to arrange a call about ", "Jeg vil gerne aftale en samtale om ")
		}
		if showBookings && s.appointmentBookingReady(ctx) {
			_, booked, err := readIntroductionEntitlement(ctx, s.pool, id)
			page.AppointmentBookingEnabled = err == nil && !booked
		}
	}
	var body bytes.Buffer
	if b.templates().ExecuteTemplate(&body, view, page) != nil ||
		(showBookings && !s.chatBookingsReady(ctx)) ||
		(page.AppointmentBookingEnabled && !s.appointmentBookingReady(ctx)) || !allowed() {
		b.render(w, r, 403, "error", "", "")
		return
	}
	b.writeRequestDocument(w, r.WithContext(ctx), status, &body, snapshot, id)
}

// Resolve both content and recipient afresh. A browser cannot supply an
// address, arbitrary mail body or a post from another channel.
func (s *Foundation) forwardAnnouncement(ctx context.Context, p Principal, key, before, lang string, allowed func() bool) bool {
	if !s.announcementMailReady(ctx) {
		return false
	}
	updates, err := s.chat.Updates(ctx, before)
	if err != nil {
		return false
	}
	for _, message := range updates.Messages {
		if message.ID != key {
			continue
		}
		to := s.suggestedContactEmail(ctx, p)
		if to == "" || !s.announcementMailReady(ctx) || !allowed() {
			return false
		}
		// Confirm retries only after the sender accepts the first request.
		recent := sha256.Sum256([]byte(key + "\n" + to))
		if previous, duplicate := s.recentForwards.LoadOrStore(recent, false); duplicate {
			confirmed, _ := previous.(bool)
			return confirmed
		}
		subject := "Announcement from Devantler Tech"
		if lang == "da" {
			subject = "Meddelelse fra Devantler Tech"
		}
		body := message.Text
		if message.Journal != "" {
			body += "\n" + message.Journal
		}
		confirmed := s.sender().Send(ctx, mail.Message{ID: "announcement-" + secret(), To: to, Subject: subject, Body: body + "\n\n" + mailContact(lang) + "\n"}) == nil
		s.recentForwards.Store(recent, confirmed)
		time.AfterFunc(time.Minute, func() { s.recentForwards.Delete(recent) })
		return confirmed
	}
	return false
}
