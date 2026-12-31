package identity

import (
	"strings"
	"testing"
	"time"
)

func TestSupportChatWaitAndConsent(t *testing.T) {
	t.Parallel()
	c := SupportConfig{RelayID: "relay", OwnerID: "person", AgentID: "agent", AgentName: "helper"}
	start := time.Date(2026, 12, 31, 12, 30, 0, 0, time.UTC)
	message := func(id, action, actor, ref string, offset time.Duration) chatPost {
		return chatPost{User: c.RelayID, ID: id, Created: start.Add(offset).UnixMilli(), Message: id,
			Props: map[string]any{"portal_action": action, "portal_actor": actor, "portal_ref": ref}}
	}
	posts := []chatPost{
		message("first", "message", "one", "", 0),
		message("follow-up", "message", "one", "", 4*time.Minute),
		{User: c.AgentID, Message: "too early"},
		{User: "other", Message: "internal"},
	}
	state := c.replay(posts, "one")
	if len(state.Lines) != 2 || state.due(start.Add(chatWait-time.Millisecond)) || !state.due(start.Add(chatWait)) {
		t.Fatal("only the first unanswered customer message starts the wait")
	}
	reply := chatPost{User: c.OwnerID, Message: "Here I am"}
	answered := c.replay(append(posts, reply), "one")
	if answered.due(start.Add(time.Hour)) {
		t.Fatal("the human replied before the timer")
	}
	posts = append(posts, message("offer", "offer", "", "first", chatWait))
	state = c.replay(posts, "one")
	if state.Offer != "offer" || state.due(start.Add(time.Hour)) || state.Agent {
		t.Fatal("an offer is sent once and never implies consent")
	}
	if _, ok := c.compose(state, "accept", "stale", "", "en"); ok {
		t.Fatal("accepted a stale offer")
	}
	if _, ok := c.compose(c.replay(posts, "two"), "accept", "offer", "", "en"); ok {
		t.Fatal("another member accepted this customer's offer")
	}
	if text, ok := c.compose(state, "message", "", "@helper yes", "en"); !ok || strings.Contains(text, "@helper") {
		t.Fatal("free text must not invoke a bot")
	}
	declined := c.replay(append(posts, message("no", "decline", "one", "offer", chatWait)), "one")
	if declined.Agent || declined.Offer != "" || declined.due(start.Add(time.Hour)) {
		t.Fatal("declining must leave the customer waiting for the owner")
	}
	posts = append(posts, message("yes", "accept", "one", "offer", chatWait), chatPost{User: c.AgentID, Message: "help"})
	if got := c.replay(posts, "one"); !got.Agent || got.Offer != "" || len(got.Lines) != 5 {
		t.Fatal("explicit consent permits assistant replies")
	}
	posts = append(posts, reply, chatPost{User: c.AgentID, Message: "late"})
	if got := c.replay(posts, "one"); got.Agent || len(got.Lines) != 6 || got.Lines[5].From != "owner" {
		t.Fatal("human takeover must suppress late assistant replies")
	}
}

func TestSupportChatAvailabilityAndRouting(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 31, 12, 30, 0, 0, time.UTC)
	c := SupportConfig{
		Origin: "https://chat.example.invalid", Token: "fixture", OwnerID: strings.Repeat("a", 26),
		AgentID: strings.Repeat("b", 26), RelayID: strings.Repeat("c", 26), AgentName: "helper",
		Workspaces: map[string]SupportThread{"one": {Channel: strings.Repeat("d", 26), Root: strings.Repeat("e", 26)}},
	}
	if !c.valid() || strings.Contains(c.notice(now, "en"), "12:30") {
		t.Fatal("no invented return time")
	}
	c.ReturnAt = now.Add(time.Hour)
	for _, lang := range []string{"en", "da"} {
		if !strings.Contains(c.notice(now, lang), "13:30") || strings.Contains(c.notice(c.ReturnAt, lang), "13:30") {
			t.Fatal("use a return time only while it is in the future")
		}
	}
	thread := c.Workspaces["one"]
	if chatBinding("one", "first", thread) == chatBinding("one", "second", thread) {
		t.Fatal("a replacement membership must invalidate an old tab")
	}
	c.Workspaces["two"] = thread
	if c.valid() {
		t.Fatal("two workspaces cannot share a channel")
	}
}
