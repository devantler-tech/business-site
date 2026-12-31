// Package mattermost bridges a staff-only Mattermost team to customer workspaces.
// It never accepts a channel selector, staff identity or server URL from a browser.
package mattermost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	errUnavailable = errors.New("chat unavailable")
	identifier     = regexp.MustCompile("^[a-z0-9]{26}$")
)

type credentials struct {
	Endpoint      string `json:"endpoint"`
	Agent         string `json:"agent"`
	Token         string `json:"token"`
	Team          string `json:"team"`
	Bridge        string `json:"bridge"`
	Owner         string `json:"owner"`
	Announcements string `json:"announcements"`
	Workspaces    string `json:"workspaces"`
}

// Client talks to the one configured Mattermost team as the bridge account.
type Client struct {
	credentials
	base string
	http *http.Client
}

// New reads the dedicated service account's projected configuration.
func New(data []byte) (*Client, error) {
	var c credentials
	if json.Unmarshal(data, &c) != nil || c.Owner == c.Bridge || c.Workspaces != "ActivePortalWorkspaces" {
		return nil, errUnavailable
	}
	if !address(c.Endpoint, false) || c.Agent != "" && !address(c.Agent, true) {
		return nil, errUnavailable
	}
	for _, id := range []string{c.Team, c.Bridge, c.Owner, c.Announcements, c.Token} {
		if !identifier.MatchString(id) {
			return nil, errUnavailable
		}
	}
	return &Client{c, strings.TrimSuffix(c.Endpoint, "/") + "/api/v4", &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// address accepts HTTPS, and plain HTTP only for a service inside the cluster.
// Only the agent's address may have a path. It never carries a credential.
func address(raw string, path bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") || (!path && strings.Trim(u.Path, "/") != "") {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && strings.HasSuffix(u.Hostname(), ".svc.cluster.local")
}

// Agent is the address of the assistant that sorts questions, or "" without one.
func (c *Client) Agent() string { return c.credentials.Agent }

// Only expose a status for a real HTTP response. Never propagate response bodies,
// URLs or transport errors into the portal's diagnostics.
func (c *Client) call(ctx context.Context, path string, input, output any) (int, error) {
	method := http.MethodGet
	var body io.Reader
	if input != nil {
		method = http.MethodPost
		data, err := json.Marshal(input)
		if err != nil {
			return 0, errUnavailable
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return 0, errUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return 0, errUnavailable
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != 200 && res.StatusCode != 201 {
		return res.StatusCode, errUnavailable
	}
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, output) != nil {
		return 0, errUnavailable
	}
	return res.StatusCode, nil
}

type channel struct {
	ID      string `json:"id"`
	Team    string `json:"team_id"`
	Creator string `json:"creator_id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Purpose string `json:"purpose"`
	Deleted int64  `json:"delete_at"`
}

func (c *Client) private(ch channel, name string) bool {
	return ch.Team == c.Team && ch.Type == "P" && ch.Name == name && ch.Deleted == 0 && identifier.MatchString(ch.ID)
}

// Workspace includes the database creation instant so a reused ID never
// inherits the previous workspace's messages.
type Workspace struct {
	ID, Label string
	Created   time.Time
}

// Key names the private channel of this workspace.
func (w Workspace) Key() string {
	return fmt.Sprintf("ws-%x", sha256.Sum256([]byte(fmt.Sprintf("%d\n%s", w.Created.UnixMicro(), w.ID))))[:51]
}

func (c *Client) lookup(ctx context.Context, w Workspace) (string, error) {
	var ch channel
	name := w.Key()
	status, err := c.call(ctx, "/teams/"+c.Team+"/channels/name/"+name, nil, &ch)
	if status == 404 {
		return "", nil
	}
	if err != nil || !c.private(ch, name) || ch.Creator != c.Bridge || ch.Purpose != name || ch.ID == c.Announcements {
		return "", errUnavailable
	}
	return ch.ID, nil
}

// Ensure creates a private channel exactly once across replicas. Read it
// back even after a conflict or lost response, and repair interrupted invites.
func (c *Client) Ensure(ctx context.Context, w Workspace, allowed func() bool) (string, error) {
	id, err := c.lookup(ctx, w)
	if err != nil {
		return "", err
	}
	if id == "" {
		if !allowed() {
			return "", errUnavailable
		}
		label := []rune(w.Label)
		payload := map[string]string{"team_id": c.Team, "name": w.Key(), "type": "P", "purpose": w.Key(), "display_name": string(label[:min(48, len(label))]) + " · " + w.Key()[3:11]}
		var created channel
		_, _ = c.call(ctx, "/channels", payload, &created)
		id, err = c.lookup(ctx, w)
		if err != nil || id == "" {
			return "", errUnavailable
		}
	}
	type membership struct {
		User    string `json:"user_id"`
		Channel string `json:"channel_id"`
	}
	var member membership
	path := "/channels/" + id + "/members"
	status, err := c.call(ctx, path+"/"+c.Owner, nil, &member)
	if status == 404 && allowed() {
		_, err = c.call(ctx, path, map[string]string{"user_id": c.Owner}, &member)
	}
	if err != nil || member.User != c.Owner || member.Channel != id {
		return "", errUnavailable
	}
	// Refuse to send customer data into a channel with unexpected participants.
	var members []membership
	if _, err := c.call(ctx, path+"?per_page=3", nil, &members); err != nil || len(members) != 2 {
		return "", errUnavailable
	}
	have := map[string]bool{}
	for _, m := range members {
		if m.Channel != id {
			return "", errUnavailable
		}
		have[m.User] = true
	}
	if !have[c.Bridge] || !have[c.Owner] {
		return "", errUnavailable
	}
	return id, nil
}

type post struct {
	ID      string `json:"id"`
	Channel string `json:"channel_id"`
	User    string `json:"user_id"`
	Message string `json:"message"`
	Created int64  `json:"create_at"`
	Deleted int64  `json:"delete_at"`
	Type    string `json:"type"`
	Root    string `json:"root_id"`
	Props   struct {
		Booking string `json:"portal_booking"`
		Event   Event  `json:"portal_chat"`
	} `json:"props"`
}

// Event metadata is trusted only on posts by the configured bridge. It is
// never parsed from message text or supplied wholesale by a browser.
type Event struct {
	Action string `json:"action"`
	Actor  string `json:"actor"`
	Ref    string `json:"ref,omitempty"`
	Lang   string `json:"lang"`
	Nonce  string `json:"nonce,omitempty"`
}

// Message is one post that a customer may see.
type Message struct {
	ID, Text  string
	Time      time.Time
	Customer  bool
	Journal   string
	Booking   string
	Invite    bool
	Event     Event
	Assistant bool
}

// A staff post can end in a single canonical English or Danish journal URL.
// Keep other markup and URLs inert, including in posts received from customers.
var journal = regexp.MustCompile(`\s+(https://devantler\.tech/(da/)?blog/[a-z0-9][a-z0-9-]{0,180}/?)$`)

func announcement(text string) (string, string) {
	text = strings.TrimSpace(text)
	if match := journal.FindStringSubmatch(text); match != nil {
		return strings.TrimSpace(strings.TrimSuffix(text, match[0])), match[1]
	}
	return text, ""
}

// Page is one page of messages. Next leads to the older ones.
type Page struct {
	Messages []Message
	Next     string
}

func (c *Client) posts(ctx context.Context, id, before string) (Page, error) {
	var page struct {
		Order []string        `json:"order"`
		Posts map[string]post `json:"posts"`
		Next  string          `json:"prev_post_id"`
	}
	path := "/channels/" + id + "/posts?per_page=50"
	if before != "" {
		if !identifier.MatchString(before) {
			return Page{}, errUnavailable
		}
		path += "&before=" + before
	}
	if _, err := c.call(ctx, path, nil, &page); err != nil {
		return Page{}, err
	}
	var messages []Message
	for _, key := range page.Order {
		p := page.Posts[key]
		if p.ID != key || !identifier.MatchString(key) || p.Channel != id {
			return Page{}, errUnavailable
		}
		if p.Deleted != 0 || p.Type != "" || strings.TrimSpace(p.Message) == "" {
			continue
		}
		customer := p.User == c.Bridge
		if id == c.Announcements {
			if p.User != c.Owner || p.Root != "" {
				continue
			}
		} else if !customer && p.User != c.Owner {
			continue
		}
		text := p.Message
		if customer {
			if p.Props.Event.Action == "answer" || p.Props.Event.Action == "offer" || p.Props.Event.Action == "handoff" || p.Props.Event.Action == "unavailable" {
				text = strings.TrimPrefix(text, "AI · Devantler Tech\n")
			}
			fence, content, found := strings.Cut(text, "\n")
			if found && len(fence) >= 3 && strings.Trim(fence, "`") == "" {
				text = strings.TrimSuffix(content, "\n"+fence)
			}
		}
		msg := Message{ID: key, Text: text, Time: time.UnixMilli(p.Created), Customer: customer}
		if customer {
			msg.Booking = p.Props.Booking
			msg.Event = p.Props.Event
		} else if id != c.Announcements && strings.HasSuffix(strings.TrimSpace(text), "[book]") {
			msg.Invite = true
			msg.Text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "[book]"))
		}
		if id == c.Announcements {
			msg.Text, msg.Journal = announcement(text)
			if msg.Text == "" || utf8.RuneCountInString(msg.Text) > 280 {
				continue
			}
		}
		messages = append(messages, msg)
	}
	result := Page{Messages: messages}
	if (page.Next != "" || len(page.Order) == 50) && len(page.Order) > 0 {
		result.Next = page.Order[len(page.Order)-1]
	}
	return result, nil
}

// Updates reads the owner's announcements, newest first.
func (c *Client) Updates(ctx context.Context, before string) (Page, error) {
	var ch channel
	if _, err := c.call(ctx, "/channels/"+c.Announcements, nil, &ch); err != nil || ch.ID != c.Announcements || !c.private(ch, "announcements") {
		return Page{}, errUnavailable
	}
	return c.posts(ctx, ch.ID, before)
}

// Conversation reads the recent messages of a workspace, oldest first.
func (c *Client) Conversation(ctx context.Context, w Workspace) ([]Message, error) {
	id, err := c.lookup(ctx, w)
	if err != nil || id == "" {
		return nil, err
	}
	page, err := c.posts(ctx, id, "")
	slices.Reverse(page.Messages)
	return page.Messages, err
}

// Send posts a customer's message.
func (c *Client) Send(ctx context.Context, w Workspace, text string, allowed func() bool) error {
	return c.Post(ctx, w, text, Event{}, allowed)
}

// Post sends a message, with the assistant's event when there is one.
func (c *Client) Post(ctx context.Context, w Workspace, text string, event Event, allowed func() bool) error {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" || !utf8.ValidString(text) || utf8.RuneCountInString(text) > 600 || strings.ContainsAny(text, "\x00\r") {
		return errUnavailable
	}
	id, err := c.Ensure(ctx, w, allowed)
	if err != nil || !allowed() {
		return errUnavailable
	}
	// Keep customer text literal in Mattermost too, including channel mentions and links.
	fence := "```"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	literal := fence + "\n" + text + "\n" + fence
	if event.Action == "answer" || event.Action == "offer" || event.Action == "handoff" || event.Action == "unavailable" {
		literal = "AI · Devantler Tech\n" + literal
	}
	payload := map[string]any{"channel_id": id, "message": literal}
	if event.Action != "" {
		payload["props"] = map[string]Event{"portal_chat": event}
	}
	var sent post
	_, err = c.call(ctx, "/posts", payload, &sent)
	if err != nil || sent.Channel != id || sent.User != c.Bridge || !identifier.MatchString(sent.ID) || sent.Props.Event != event {
		return errUnavailable
	}
	return nil
}

// Booking contains only the public status, meeting interval and a one-way
// delivery key. The portal keeps calendar, customer and reservation IDs private.
type Booking struct {
	Key, Text string
	Since     time.Time
}

// Notify retries ambiguous writes by looking up the durable key on posts
// authored by this bridge. Bound the work and decline to post on partial reads.
func (c *Client) Notify(ctx context.Context, w Workspace, b Booking, allowed func() bool) error {
	id, err := c.Ensure(ctx, w, allowed)
	if err != nil {
		return err
	}
	before := ""
	for range 40 {
		page, err := c.posts(ctx, id, before)
		if err != nil {
			return err
		}
		done := page.Next == ""
		for _, m := range page.Messages {
			if m.Booking == b.Key {
				return nil
			}
			if m.Time.Before(b.Since.Add(-time.Minute)) {
				done = true
			}
		}
		if !done {
			before = page.Next
			continue
		}
		if !allowed() {
			return errUnavailable
		}
		payload := map[string]any{"channel_id": id, "message": b.Text, "props": map[string]string{"portal_booking": b.Key}}
		var sent post
		_, err = c.call(ctx, "/posts", payload, &sent)
		if err != nil || sent.Channel != id || sent.User != c.Bridge || sent.Props.Booking != b.Key || !identifier.MatchString(sent.ID) {
			return errUnavailable
		}
		return nil
	}
	return errUnavailable
}
