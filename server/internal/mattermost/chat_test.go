package mattermost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	creds := credentials{"https://chat.example.invalid", "", strings.Repeat("x", 26), strings.Repeat("t", 26), strings.Repeat("b", 26), strings.Repeat("o", 26), strings.Repeat("a", 26), "ActivePortalWorkspaces"}
	data, _ := json.Marshal(creds)
	c, err := New(data)
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+creds.Token {
			t.Error("wrong credentials")
		}
		handler(w, r)
	}))
	t.Cleanup(api.Close)
	c.base = api.URL
	c.http.Transport = api.Client().Transport
	return c
}

func TestAnnouncements(t *testing.T) {
	for _, test := range []string{"private", "public", "internal", "other team", "other channel", "redirect"} {
		t.Run(test, func(t *testing.T) {
			var c *Client
			c = testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/channels/"+c.Announcements {
					ch := channel{ID: c.Announcements, Name: "announcements", Type: "P", Team: c.Team}
					switch test {
					case "public":
						ch.Type = "O"
					case "internal":
						ch.Name = "internal"
					case "other team":
						ch.Team = c.Owner
					case "redirect":
						http.Redirect(w, r, "/other", http.StatusFound)
						return
					}
					_ = json.NewEncoder(w).Encode(ch)
					return
				}
				if r.URL.Path != "/channels/"+c.Announcements+"/posts" {
					t.Error("unexpected route")
				}
				id := c.Announcements
				if test == "other channel" {
					id = c.Bridge
				}
				posts := map[string]post{}
				var order []string
				for _, p := range []post{
					{User: c.Owner, Message: "announced"},
					{User: c.Bridge, Message: "not staff"},
					{User: c.Owner, Message: "reply", Root: c.Owner},
					{User: c.Owner, Message: "deleted", Deleted: 1},
					{User: c.Owner, Message: "system", Type: "system_join_channel"},
				} {
					p.ID = strings.Repeat(string(rune('a'+len(order))), 26)
					p.Channel = id
					posts[p.ID] = p
					order = append(order, p.ID)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"order": order, "posts": posts})
			})
			page, err := c.Updates(t.Context(), "")
			got := page.Messages
			if test == "private" {
				if err != nil || len(got) != 1 || got[0].Text != "announced" {
					t.Fatal("wrong announcement selection")
				}
			} else if err == nil || len(got) != 0 {
				t.Fatal("unexpected access")
			}
		})
	}
}

func TestChannelBinding(t *testing.T) {
	a := Workspace{ID: "first", Label: "Same", Created: time.Now()}
	b := a
	b.ID = "second"
	reused := a
	reused.Created = reused.Created.Add(time.Second)
	if a.Key() == b.Key() || a.Key() == reused.Key() {
		t.Fatal("different workspaces shared a channel")
	}
	for _, test := range []string{"internal", "renamed", "foreign", "archived", "revoked"} {
		t.Run(test, func(t *testing.T) {
			var c *Client
			c = testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Error("unexpected write")
					return
				}
				id := strings.Repeat("k", 26)
				if r.URL.Path == "/channels/"+id+"/members" {
					_ = json.NewEncoder(w).Encode([]map[string]string{{"user_id": c.Bridge, "channel_id": id}, {"user_id": c.Owner, "channel_id": id}})
					return
				}
				if r.URL.Path == "/channels/"+id+"/members/"+c.Owner {
					_ = json.NewEncoder(w).Encode(map[string]string{"channel_id": id, "user_id": c.Owner})
					return
				}
				if r.URL.Path != "/teams/"+c.Team+"/channels/name/"+a.Key() {
					t.Error("wrong lookup")
				}
				ch := channel{ID: id, Team: c.Team, Creator: c.Bridge, Name: a.Key(), Purpose: a.Key(), Type: "P"}
				switch test {
				case "internal":
					ch.Name = "internal"
				case "renamed":
					ch.Purpose = b.Key()
				case "foreign":
					ch.Creator = c.Owner
				case "archived":
					ch.Deleted = 1
				}
				_ = json.NewEncoder(w).Encode(ch)
			})
			if c.Send(context.Background(), a, "Hi", func() bool { return test != "revoked" }) == nil {
				t.Fatal("unexpected send")
			}
		})
	}
}

func TestChatCredentialsAndText(t *testing.T) {
	if _, err := New([]byte("{}")); err == nil {
		t.Fatal("accepted empty projection")
	}
	c := testClient(t, func(_ http.ResponseWriter, _ *http.Request) { t.Error("invalid input reached network") })
	for _, text := range []string{"  ", "x\x00", strings.Repeat("ø", 601)} {
		if c.Send(t.Context(), Workspace{}, text, func() bool { return true }) == nil {
			t.Fatal("invalid text")
		}
	}
}

func TestJournalLinks(t *testing.T) {
	for _, link := range []string{"https://devantler.tech/blog/one/", "https://devantler.tech/da/blog/nyt/"} {
		text, got := announcement("Read this\n" + link)
		if text != "Read this" || got != link {
			t.Fatal("missing journal link")
		}
	}
	for _, link := range []string{"https://devantler.tech.example/blog/post/", "https://devantler.tech/blog/../", "javascript:alert(1)", "https://devantler.tech/blog/post/?secret=1"} {
		if _, got := announcement("No " + link); got != "" {
			t.Fatal("unexpected link")
		}
	}
}

func TestAnnouncementsPaginationAndInvitations(t *testing.T) {
	var c *Client
	channel := strings.Repeat("c", 26)
	last := strings.Repeat("l", 26)
	c = testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/channels/"+c.Announcements {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": c.Announcements, "team_id": c.Team, "name": "announcements", "type": "P"})
			return
		}
		user := c.Owner
		if r.URL.Query().Get("before") == last {
			user = c.Bridge
		}
		ch := c.Announcements
		if r.URL.Path == "/channels/"+channel+"/posts" {
			ch = channel
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"order": []string{last}, "prev_post_id": c.Owner, "posts": map[string]post{last: {ID: last, Channel: ch, User: user, Message: "A call? [book]"}}})
	})
	archive, err := c.Updates(t.Context(), "")
	if err != nil || len(archive.Messages) != 1 || archive.Messages[0].Invite || archive.Next != last {
		t.Fatal("wrong archive or cursor")
	}
	next, err := c.Updates(t.Context(), archive.Next)
	if err != nil || len(next.Messages) != 0 {
		t.Fatal("ignored cursor")
	}
	if _, err = c.Updates(t.Context(), "?channel_id=other"); err == nil {
		t.Fatal("invalid cursor")
	}
	invites, err := c.posts(t.Context(), channel, "")
	if err != nil || !invites.Messages[0].Invite || invites.Messages[0].Text != "A call?" {
		t.Fatal("missing invitation")
	}
	replies, err := c.posts(t.Context(), channel, last)
	if err != nil || replies.Messages[0].Invite {
		t.Fatal("customer issued an invitation")
	}
}

func TestConnectionAddresses(t *testing.T) {
	const https, service = "https://chat.example.invalid", "http://agent.example.svc.cluster.local:8080/agents/example"
	for _, test := range []struct {
		endpoint, agent string
		valid           bool
	}{
		{https, "", true},
		{https + "/", "", true},
		{https, service, true},
		{https, "https://agent.example.invalid/agents/example", true},
		{"http://chat.example.svc.cluster.local:8065", "", true},
		{"", "", false},
		{"chat.example.invalid", "", false},
		{"http://chat.example.invalid", "", false},
		{"http://chat.example.svc.cluster.local.example.invalid", "", false},
		{"https://name:word@chat.example.invalid", "", false},
		{https + "/team", "", false},
		{https + "?team=other", "", false},
		{https, "http://agent.example.invalid/agents/example", false},
		{https, service + "#other", false},
	} {
		id := func(letter string) string { return strings.Repeat(letter, 26) }
		data, err := json.Marshal(credentials{test.endpoint, test.agent, id("x"), id("t"), id("b"), id("o"), id("a"), "ActivePortalWorkspaces"})
		if err != nil {
			t.Fatal(err)
		}
		c, err := New(data)
		if (err == nil) != test.valid {
			t.Errorf("endpoint %q and agent %q: %v", test.endpoint, test.agent, err)
			continue
		}
		if test.valid && (strings.Count(c.base, "//") != 1 || !strings.HasSuffix(c.base, "/api/v4") || c.Agent() != test.agent) {
			t.Errorf("endpoint %q became %q", test.endpoint, c.base)
		}
	}
}
