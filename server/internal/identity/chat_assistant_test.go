// cspell:words chatbesked møde unreviewed
package identity

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mattermost"
)

type assistantFixture struct {
	chatFixture
	dropAnswer bool
	history    []mattermost.Message
}

func (c *assistantFixture) Conversation(context.Context, mattermost.Workspace) ([]mattermost.Message, error) {
	return c.history, nil
}
func (c *assistantFixture) Post(_ context.Context, w mattermost.Workspace, text string, e mattermost.Event, allowed func() bool) error {
	if !allowed() || c.dropAnswer && e.Action == "answer" {
		return ErrDenied
	}
	c.history = append(c.history, mattermost.Message{ID: fmt.Sprint(len(c.history) + 1), Time: time.Now(), Text: text, Event: e, Customer: true})
	return nil
}

func TestChatAssistantHandoff(t *testing.T) {
	for _, scenario := range []string{"decline", "stop", "owner", "answer", "outage", "restart", "superseded", "write failure", "queued", "revoked", "disabled"} {
		t.Run(scenario, func(t *testing.T) {
			b := newBrowserFixture(t)
			s := b.svc
			c := &assistantFixture{}
			s.chat = c
			s.chatWake = make(chan chatTurn, 2)
			called := 0
			s.chatClassify = func(ctx context.Context, key, question string) (chatVerdict, error) {
				called++
				if len(key) != 64 || question != "Kan vi aftale et møde?" {
					t.Fatal("wrong model input")
				}
				if scenario == "outage" {
					return chatVerdict{}, ErrDenied
				}
				if scenario == "owner" {
					c.history = append(c.history, mattermost.Message{Text: "Nikolai here!", Time: time.Now()})
				}
				return chatVerdict{Topic: "call"}, nil
			}
			triageSignIn(t, b, customerSubject, "spruce", "client")
			seedAppointmentWorkspaces(t, b.pool, "spruce")
			flags := []string{"portal-identity", "portal-chat", "portal-chat-ai"}
			setFixturePortalFlags(t, b, flags, []any{true, true, true})
			page := func() string { return mustPage(t, b, chatPath+"?lang=da") }
			form := func() url.Values { return workNativeForm(t, page(), "chat") }
			post := func(f url.Values, want int) {
				t.Helper()
				f.Set("lang", "da")
				if status, _, _ := b.request(http.MethodPost, chatPath, f, b.site.URL); status != want {
					t.Fatalf("post got %d want %d", status, want)
				}
			}
			sweep := func() {
				t.Helper()
				if err := s.sweepChat(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			question := form()
			question.Set("message", "Hello")
			post(question, 303)
			post(question, 303)
			sweep()
			if len(c.history) != 1 || called != 0 {
				t.Fatal("duplicate send or premature offer")
			}
			c.history[0].Time = time.Now().Add(-chatWait - time.Second)
			next := form()
			next.Set("message", "Kan vi aftale et møde?")
			post(next, 303)
			sweep()
			sweep()
			if len(c.history) != 3 || c.history[2].Event.Action != "offer" || called != 0 || !strings.Contains(page(), "Anthropic") || !strings.Contains(page(), "Spørg AI") {
				t.Fatal("expected one offer without inference")
			}
			reply := form()
			reply.Set("action", "accept-anthropic")
			reply.Set("ref", "unrelated")
			post(reply, 503)
			reply.Set("ref", "3")
			reply.Set("action", "accept")
			post(reply, 503)
			reply.Set("action", "accept-anthropic")
			if scenario == "decline" {
				reply.Set("action", "decline")
			}
			post(reply, 303)
			if scenario == "decline" {
				sweep()
				if called != 0 || strings.Contains(page(), "Spørg AI") {
					t.Fatal("decline was ignored")
				}
				return
			}
			if len(s.chatWake) != 1 || !strings.Contains(page(), "Stop AI-hjælp") {
				t.Fatal("missing stop control")
			}
			post(reply, 303)
			if len(s.chatWake) != 1 {
				t.Fatal("duplicate consent woke classifier")
			}
			turn := <-s.chatWake
			if scenario == "superseded" {
				next := form()
				next.Set("message", "Kan vi aftale et møde?")
				post(next, 303)
				if err := s.checkAssistant(t.Context(), turn.workspace, &turn); err != nil || called != 0 {
					t.Fatal("previous wake-up spent allowance on the next question")
				}
				if len(s.chatWake) != 1 {
					t.Fatal("follow-up did not wake classifier")
				}
				turn = <-s.chatWake
			}
			c.history = append(c.history, mattermost.Message{Customer: true, Text: "Other member's question", Time: time.Now(), Event: mattermost.Event{Action: "message", Actor: "other"}})
			switch scenario {
			case "stop":
				f := form()
				f.Set("action", "stop")
				f.Set("ref", "4")
				post(f, 303)
			case "write failure":
				c.dropAnswer = true
			case "queued":
				c.history[3].Time = time.Now().Add(-chatDeadline - time.Second)
			case "disabled":
				setFixturePortalFlags(t, b, flags, []any{true, true, false})
			case "revoked":
				if _, err := b.pool.Exec(t.Context(), "UPDATE portal_memberships SET revoked=true WHERE client_id='spruce'"); err != nil {
					t.Fatal(err)
				}
			}
			sweep()
			if called != 0 {
				t.Fatal("sweeper attempted inference")
			}
			if scenario != "restart" {
				_ = s.checkAssistant(t.Context(), turn.workspace, &turn)
			}
			if scenario == "write failure" || scenario == "restart" {
				c.history[3].Time = time.Now().Add(-2 * chatDeadline)
			}
			sweep()
			sweep()
			switch scenario {
			case "restart", "queued", "write failure":
				want := 0
				if scenario == "write failure" {
					want = 1
				}
				if called != want || !strings.Contains(page(), "AI-hjælp er ikke tilgængelig") || strings.Contains(page(), "Stop AI-hjælp") {
					t.Fatal("lost worker or write should hand off without another model call", called)
				}
			case "superseded":
				if called != 1 || !strings.Contains(page(), "En chatbesked booker ikke") {
					t.Fatal("latest pending question was missed")
				}
			case "stop", "disabled", "revoked":
				if called != 0 {
					t.Fatal("model ran without current consent")
				}
			case "owner":
				if called != 1 || len(c.history) != 6 || strings.Contains(page(), "Stop AI-hjælp") {
					t.Fatal("late model response escaped takeover")
				}
			case "outage":
				if called != 1 || !strings.Contains(page(), "AI-hjælp er ikke tilgængelig") || strings.Contains(page(), "Stop AI-hjælp") {
					t.Fatal("outage did not hand back to staff")
				}
			case "answer":
				if called != 1 || len(c.history) != 6 || !strings.Contains(page(), "En chatbesked booker ikke") || !strings.Contains(page(), `data-author="assistant"`) {
					t.Fatal("expected one labelled answer")
				}
			}
		})
	}
}

func TestChatAssistantTimeline(t *testing.T) {
	now := time.Now()
	msg := func(action, id, ref string) mattermost.Message {
		return mattermost.Message{Customer: true, ID: id, Time: now, Event: mattermost.Event{Action: action, Actor: "member", Ref: ref}}
	}
	first := msg("message", "1", "")
	a, _ := replayChat([]mattermost.Message{first}, now)
	if a.due(now.Add(chatWait-time.Millisecond)) || !a.due(now.Add(chatWait)) {
		t.Fatal("wrong wait boundary")
	}
	staff := mattermost.Message{Text: "Here", Time: now.Add(chatWait - time.Second)}
	a, _ = replayChat([]mattermost.Message{first, staff}, now.Add(chatWait))
	if a.due(now.Add(chatWait)) {
		t.Fatal("staff reply did not end wait")
	}
	offer := msg("offer", "2", "1")
	legacy := msg("accept", "3", "2")
	a, _ = replayChat([]mattermost.Message{first, offer, legacy}, now)
	if a.active != "" {
		t.Fatal("consent carried over from a different provider")
	}
	accept := msg("accept-anthropic", "3", "2")
	overlap := []mattermost.Message{first, offer, accept}
	for i := range chatMaxQuestions {
		overlap = append(overlap, msg("message", fmt.Sprint(i+4), ""))
	}
	a, _ = replayChat(overlap, now)
	if a.active != "" || a.pending {
		t.Fatal("overlapping messages exceeded consent")
	}
	history := []mattermost.Message{first, offer, accept, msg("answer", "4", "1")}
	for i := 1; i < chatMaxQuestions; i++ {
		id := fmt.Sprint(i*2 + 3)
		history = append(history, msg("message", id, ""), msg("answer", fmt.Sprint(i*2+4), id))
	}
	a, _ = replayChat(history, now)
	if a.active != "" || a.pending {
		t.Fatal("consent exceeded message limit")
	}
	for _, action := range []string{"handoff", "unavailable"} {
		a, _ = replayChat([]mattermost.Message{first, offer, accept, msg(action, "4", "1")}, now)
		if a.active != "" || a.pending {
			t.Fatal("assistant stayed active after handoff")
		}
	}
	other := accept
	other.Event.Actor = "other"
	a, _ = replayChat([]mattermost.Message{first, offer, other}, now)
	if a.pending || a.active != "" {
		t.Fatal("another member consented")
	}
	a, _ = replayChat([]mattermost.Message{first, offer, accept}, now.Add(chatConsent))
	if a.pending || a.active != "" {
		t.Fatal("consent did not expire")
	}
	_, visible := replayChat([]mattermost.Message{first, offer, accept, staff, msg("answer", "4", "1")}, now)
	if len(visible) != 4 {
		t.Fatal("late AI post exposed")
	}
}

type chatTransport func(*http.Request) (*http.Response, error)

func (f chatTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const testAgentURL = "https://agent.example.invalid/agents/example/portal-chat"

func TestChatModelBoundary(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	const prefix = "[lane] the run starts on " + chatAgentModel + "\n"
	const usage = "\n[lane] this turn used 100 input, 0 cached, 0 written, 8 output tokens"
	mark := "TOPIC-" + key[:16] + " "
	for _, topic := range []string{"call", "change", "news", "privacy", "request", "move", "issue", "quote", "handoff", "help", "other", "[book]", ""} {
		count := 0
		agent := newChatAgent(testAgentURL)
		agent.poll = time.Nanosecond
		agent.client.Transport = chatTransport(func(r *http.Request) (*http.Response, error) {
			var rpc struct {
				ID, Method string
				Params     json.RawMessage
			}
			if r.URL.String() != testAgentURL || r.Header.Get("Authorization") != "" || r.Header.Get("A2A-Version") != "1.0" || json.NewDecoder(r.Body).Decode(&rpc) != nil {
				t.Fatal("incorrect agent request")
			}
			count++
			var result string
			switch rpc.Method {
			case "SendMessage":
				if count != 1 || !strings.Contains(string(rpc.Params), "example question") || !strings.Contains(string(rpc.Params), "chat-"+key) {
					t.Fatal("incorrect prompt")
				}
				result = `{"task":{"id":"fixture","status":{"state":"TASK_STATE_WORKING"}}}`
			case "GetTask":
				if count != 2 || string(rpc.Params) != `{"id":"fixture"}` {
					t.Fatal("wrong task")
				}
				result = fmt.Sprintf(`{"id":"fixture","status":{"state":"TASK_STATE_COMPLETED","message":{"parts":[{"text":%q}]}}}`, prefix+mark+topic+usage)
			default:
				t.Fatal("unexpected method")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":%s}`, rpc.ID, result)))}, nil
		})
		verdict, err := agent.classify(t.Context(), key, "example question")
		text, _ := chatAdvice("en", verdict.Topic)
		if topic == "" || topic == "[book]" {
			if err == nil || text != "" {
				t.Fatal("unreviewed model text was forwarded")
			}
		} else if err != nil || text == "" || len(text) > 600 || count != 2 {
			t.Fatal("missing reviewed advice")
		}
	}
	for _, part := range []chatPart{
		{Text: mark + "call" + usage},
		{Text: prefix + mark + "call"},
		{Text: prefix + "TOPIC-wrong call" + usage},
		{Text: prefix + mark + "call\n" + mark + "news" + usage},
		{Text: prefix + mark + "call\n[lane] this reply is served by another-model" + usage},
		{Text: prefix + mark + "call" + usage, Data: json.RawMessage(`{"name":"Tool"}`)},
	} {
		var task chatTask
		task.Status.State = "TASK_STATE_COMPLETED"
		task.Status.Message.Parts = []chatPart{part}
		if _, err := task.read(key[:16]); err == nil {
			t.Fatal("invalid agent response accepted")
		}
	}
}

func TestChatAgentCancelsUnfinishedTask(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls []string
	agent := newChatAgent(testAgentURL)
	agent.client.Transport = chatTransport(func(r *http.Request) (*http.Response, error) {
		var rpc struct{ ID, Method string }
		if json.NewDecoder(r.Body).Decode(&rpc) != nil {
			t.Fatal("bad request")
		}
		calls = append(calls, rpc.Method)
		if rpc.Method == "SendMessage" {
			cancel()
		}
		if rpc.Method == "CancelTask" && r.Context().Err() != nil {
			t.Fatal("cancel request already expired")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"id":%q,"result":{"task":{"id":"fixture","status":{"state":"TASK_STATE_WORKING"}}}}`, rpc.ID)))}, nil
	})
	if _, err := agent.classify(ctx, secret(), "test"); err == nil || strings.Join(calls, ",") != "SendMessage,CancelTask" {
		t.Fatal("unfinished agent request was not stopped")
	}
}
