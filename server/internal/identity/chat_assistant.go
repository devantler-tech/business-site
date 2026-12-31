// cspell:words hashtextextended
// cspell:words besked kagent svaret svartid

package identity

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"regexp"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mattermost"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

const chatWait = 5 * time.Minute
const chatMaxQuestions = 4
const chatConsent = 30 * time.Minute

func (s *Foundation) chatAIReady(ctx context.Context) bool {
	if !s.chatReady(ctx) || s.chatClassify == nil {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-chat-ai", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

// A successful, non-duplicate submission can wake the classifier once. A
// queued wake-up contains no text and can never authorize a later question.
type chatTurn struct {
	workspace    mattermost.Workspace
	actor, nonce string
}

type assistantState struct {
	pendingNonce                string
	pendingSince                time.Time
	first, actor, offer, active string
	start, expires              time.Time
	question                    mattermost.Message
	pending                     bool
	questions                   int
}

func (a assistantState) due(now time.Time) bool {
	return a.first != "" && a.offer == "" && a.active == "" && a.actor != "" && !now.Before(a.start.Add(chatWait)) && now.Before(a.start.Add(24*time.Hour))
}

func (a *assistantState) expire(now time.Time) {
	if !a.expires.IsZero() && !now.Before(a.expires) {
		a.active, a.offer, a.actor, a.pending = "", "", "", false
	}
}

// Replay only bridge metadata. A booking is never a prompt. A staff reply
// always takes over, including when a model result was already in flight.
func replayChat(history []mattermost.Message, now time.Time) (assistantState, []mattermost.Message) {
	var a assistantState
	visible := make([]mattermost.Message, 0, len(history))
	for _, m := range history {
		a.expire(m.Time)
		e := m.Event
		switch {
		case m.Booking != "":
		case !m.Customer:
			a = assistantState{}
		case e.Action == "":
		case e.Action == "message":
			if a.first == "" && e.Actor != "" {
				a = assistantState{first: m.ID, actor: e.Actor, start: m.Time}
			}
			if e.Actor != "" && e.Actor == a.actor {
				if a.active != "" {
					if a.questions >= chatMaxQuestions {
						// Count submitted questions even if the previous reply is still in flight.
						a.active, a.actor, a.pending = "", "", false
						break
					}
					a.questions++
				}
				a.question = m
				a.pending = a.active != ""
				a.pendingNonce, a.pendingSince = e.Nonce, m.Time
			}
		case e.Actor == "" || e.Actor != a.actor || e.Ref == "":
			continue
		case e.Action == "offer":
			if e.Ref != a.first || a.offer != "" || a.active != "" {
				continue
			}
			a.offer, a.expires = m.ID, m.Time.Add(chatConsent)
			m.Assistant = true
		case e.Action == "accept-anthropic" || e.Action == "decline":
			if e.Ref != a.offer {
				continue
			}
			a.offer = ""
			if e.Action == "accept-anthropic" {
				a.questions = 1
				a.pendingNonce, a.pendingSince = e.Nonce, m.Time
				a.active, a.expires, a.pending = m.ID, m.Time.Add(chatConsent), true
			} else {
				a.actor = ""
			}
		case e.Action == "stop":
			if e.Ref != a.active {
				continue
			}
			a.active, a.actor, a.pending = "", "", false
		case e.Action == "answer" || e.Action == "handoff" || e.Action == "unavailable":
			if !a.pending || e.Ref != a.question.ID {
				continue
			}
			a.pending = false
			m.Assistant = true
			if e.Action != "answer" || a.questions >= chatMaxQuestions {
				a.active, a.actor = "", ""
			}
		default:
			continue
		}
		visible = append(visible, m)
	}
	a.expire(now)
	return a, visible
}

func chatWords(lang, en, da string) string {
	if lang == "da" {
		return da
	}
	return en
}

var chatNonce = regexp.MustCompile("^[A-Za-z0-9-]{24,64}$")

// Serialize consent changes and the final post across replicas. Never keep
// this lock while running inference, so a customer can stop immediately.
func (s *Foundation) chatChange(ctx context.Context, w mattermost.Workspace, run func([]mattermost.Message) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ErrDenied
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var locked bool
	if tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended($1, 0))", "chat:"+w.Key()).Scan(&locked) != nil || !locked {
		return ErrDenied
	}
	history, err := s.chat.Conversation(ctx, w)
	if err != nil {
		return err
	}
	return run(history)
}

func (s *Foundation) submitChat(ctx context.Context, w mattermost.Workspace, actor, lang string, fields url.Values, allowed func() bool) error {
	action := fields.Get("action")
	if len(fields["action"]) > 1 || len(fields["nonce"]) > 1 {
		return ErrDenied
	}
	if action == "" {
		if len(fields["message"]) != 1 {
			return ErrDenied
		}
		if !s.chatAIReady(ctx) {
			return s.chat.Post(ctx, w, fields.Get("message"), mattermost.Event{}, allowed)
		}
		action = "message"
	}
	if !s.chatAIReady(ctx) || !chatNonce.MatchString(fields.Get("nonce")) {
		return ErrDenied
	}
	event := mattermost.Event{Action: action, Actor: actor, Lang: lang, Nonce: fields.Get("nonce")}
	wake := false
	err := s.chatChange(ctx, w, func(history []mattermost.Message) error {
		for _, m := range history {
			if m.Customer && m.Event.Actor == actor && m.Event.Nonce == event.Nonce {
				return nil
			}
		}
		a, _ := replayChat(history, time.Now())
		text := fields.Get("message")
		if action != "message" {
			event.Ref = fields.Get("ref")
			if a.actor != actor || len(fields["ref"]) != 1 || event.Ref == "" || len(fields["message"]) != 0 {
				return ErrDenied
			}
			switch action {
			case "accept-anthropic", "decline":
				if event.Ref != a.offer {
					return ErrDenied
				}
			case "stop":
				if event.Ref != a.active {
					return ErrDenied
				}
			default:
				return ErrDenied
			}
			text = chatWords(lang, "I’ll wait for Nikolai.", "Jeg venter på Nikolai.")
			if action == "accept-anthropic" {
				text = chatWords(lang, "Yes, I’d like AI help.", "Ja tak til AI-hjælp.")
			}
		} else if len(fields["message"]) != 1 {
			return ErrDenied
		}
		wake = action == "accept-anthropic" || action == "message" && a.active != "" && actor == a.actor
		return s.chat.Post(ctx, w, text, event, func() bool { return s.chatAIReady(ctx) && allowed() })
	})
	if err == nil && wake {
		select {
		case s.chatWake <- chatTurn{workspace: w, actor: actor, nonce: event.Nonce}:
		default:
		} // A full queue leaves the message for staff on the next sweep.
	}
	return err
}

// Recheck the membership incarnation independently of any browser session.
func (s *Foundation) assistantAllowed(ctx context.Context, w mattermost.Workspace, actor string) bool {
	if actor == "" || !s.chatAIReady(ctx) {
		return false
	}
	current, err := s.chatWorkspace(ctx, w.ID)
	if err != nil || current.Key() != w.Key() {
		return false
	}
	rows, err := s.pool.Query(ctx, "SELECT incarnation::text FROM portal_memberships WHERE client_id=$1 AND issuer=$2 AND role='client' AND NOT revoked", w.ID, s.broker.issuer)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var p Principal
		if rows.Scan(&p.membershipIncarnation) != nil {
			return false
		}
		if chatBinding(p, w) == actor {
			return true
		}
	}
	return false
}

func (s *Foundation) checkAssistant(ctx context.Context, w mattermost.Workspace, turn *chatTurn) error {
	history, err := s.chat.Conversation(ctx, w)
	if err != nil {
		return err
	}
	a, _ := replayChat(history, time.Now())
	deadline := a.pendingSince.Add(chatDeadline)
	switch {
	case turn != nil:
		if !a.pending || a.actor != turn.actor || turn.nonce == "" || a.pendingNonce != turn.nonce {
			return nil
		}
	case a.pending:
		// A restarted worker cannot know whether the model received this message.
		// Leave time for a result in flight. Never spend the allowance twice.
		if time.Now().Before(deadline.Add(2 * time.Second)) {
			return nil
		}
	case !a.due(time.Now()):
		return nil
	}
	allowed := func() bool { return s.assistantAllowed(ctx, w, a.actor) }
	if !allowed() {
		return ErrDenied
	}
	lang := a.question.Event.Lang
	event := mattermost.Event{Action: "offer", Actor: a.actor, Ref: a.first, Lang: lang}
	text := chatWords(lang,
		"Nikolai hasn’t replied yet. There’s no confirmed return time. Would you like AI help with your latest question?",
		"Nikolai har ikke svaret endnu. Der er ingen bekræftet svartid. Vil du have AI-hjælp til dit seneste spørgsmål?")
	if a.pending {
		event.Action, event.Ref = "answer", a.question.ID
		// Only this member's latest question, never history, other members,
		// Mattermost identifiers, booking details or staff messages.
		key := fmt.Sprintf("%x", sha256.Sum256([]byte("kagent-chat-v1\n"+w.Key()+"\n"+a.active+"\n"+a.question.ID)))
		var verdict chatVerdict
		agentErr := ErrDenied
		if turn != nil && time.Now().Before(deadline) {
			inference, cancel := context.WithDeadline(ctx, deadline)
			verdict, agentErr = s.chatClassify(inference, key, a.question.Text)
			if inference.Err() != nil {
				agentErr = ErrDenied
			}
			cancel()
		}
		text, err = chatAdvice(lang, verdict.Topic)
		if verdict.Topic == "handoff" || verdict.Topic == "other" {
			event.Action = "handoff"
		}
		if err != nil || agentErr != nil {
			event.Action = "unavailable"
			text = chatWords(lang, "AI help is unavailable. Your message is still here for Nikolai.", "AI-hjælp er ikke tilgængelig. Din besked er stadig her til Nikolai.")
		}
	}
	return s.chatChange(ctx, w, func(latest []mattermost.Message) error {
		b, _ := replayChat(latest, time.Now())
		if b.first != a.first || b.actor != a.actor || b.active != a.active || b.pending != a.pending || b.pendingNonce != a.pendingNonce || b.question.ID != a.question.ID || (!b.pending && !b.due(time.Now())) {
			return nil
		}
		return s.chat.Post(ctx, w, text, event, allowed)
	})
}

// RunChatAI runs the timer independently of the answer queue. No database connection
// or cross-workspace lock is held during an external classification.
func (s *Foundation) RunChatAI(ctx context.Context, _ time.Duration) {
	if s.chat == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(20 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				_ = s.sweepChat(ctx)
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			<-done
			return
		case turn := <-s.chatWake:
			short, cancel := context.WithTimeout(ctx, 15*time.Second)
			if s.chatAIReady(short) {
				_ = s.checkAssistant(short, turn.workspace, &turn)
			}
			cancel()
		}
	}
}

func (s *Foundation) sweepChat(ctx context.Context) error {
	if !s.chatAIReady(ctx) {
		return nil
	}
	return s.withRunLock(ctx, 0x636861746169, func(conn *pgx.Conn) error {
		rows, err := conn.Query(ctx, chatWorkspaces, operatorWorkspace, previewWorkspace, s.broker.issuer)
		if err != nil {
			return err
		}
		workspaces, err := pgx.CollectRows(rows, pgx.RowToStructByPos[mattermost.Workspace])
		if err != nil {
			return err
		}
		for _, w := range workspaces {
			if !s.chatAIReady(ctx) {
				return ErrDenied
			}
			short, cancel := context.WithTimeout(ctx, 35*time.Second)
			_ = s.checkAssistant(short, w, nil)
			cancel()
		}
		return nil
	})
}
