// cspell:words hvornår forventer assistenten

package identity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
)

const chatPath = "/portal/support-chat"
const chatWait = 5 * time.Minute

// SupportConfig comes from a private projection. Every customer gets a separate
// private channel and a dedicated thread within it. Channel history is private.
type SupportConfig struct {
	Origin, Token, RelayID, OwnerID, AgentID, AgentName string
	ReturnAt                                            time.Time
	Workspaces                                          map[string]SupportThread
}

// SupportThread binds one workspace to a private channel and a root post.
type SupportThread struct {
	Channel, Root string
}

var chatID = regexp.MustCompile("^[a-z0-9]{26}$")
var chatName = regexp.MustCompile("^[a-z][a-z0-9._-]{2,21}$")
var chatNonce = regexp.MustCompile("^[a-f0-9-]{36}$")
var errChat = errors.New("workspace chat unavailable")

// LinkSupportChat installs the projection reader before the browser starts.
func (s *Foundation) LinkSupportChat(read func(*SupportConfig) bool) {
	s.readSupport = read
}

func (s *Foundation) chatConfig(ctx context.Context) (SupportConfig, bool) {
	var c SupportConfig
	if s.readSupport == nil || !s.ready(ctx) {
		return c, false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-support-chat", false, openfeature.NewEvaluationContext("", nil))
	if err != nil || !on || s.flags.State() != openfeature.ReadyState || !s.readSupport(&c) {
		return SupportConfig{}, false
	}
	return c, c.valid()
}

func (c SupportConfig) valid() bool {
	u, err := url.Parse(c.Origin)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
		c.Origin != "https://"+u.Host || c.Token == "" || !chatName.MatchString(c.AgentName) {
		return false
	}
	if !chatID.MatchString(c.RelayID) || !chatID.MatchString(c.OwnerID) || !chatID.MatchString(c.AgentID) ||
		c.OwnerID == c.RelayID || c.AgentID == c.OwnerID || c.AgentID == c.RelayID {
		return false
	}
	seen := map[string]bool{}
	for client, t := range c.Workspaces {
		if client == "" || !chatID.MatchString(t.Channel) || !chatID.MatchString(t.Root) ||
			seen[t.Channel] || seen[t.Root] || t.Channel == t.Root {
			return false
		}
		seen[t.Channel], seen[t.Root] = true, true
	}
	return len(c.Workspaces) > 0
}

type chatPost struct {
	ID      string         `json:"id,omitempty"`
	Channel string         `json:"channel_id"`
	Root    string         `json:"root_id"`
	User    string         `json:"user_id,omitempty"`
	Created int64          `json:"create_at,omitempty"`
	Deleted int64          `json:"delete_at,omitempty"`
	Message string         `json:"message"`
	Props   map[string]any `json:"props"`
}

type chatLine struct {
	From string `json:"from"`
	Text string `json:"text"`
}

type chatState struct {
	Lines []chatLine `json:"lines"`
	Offer string     `json:"offer,omitempty"`
	Agent bool       `json:"agent"`

	first, actor, lang, offered string
	waiting                     time.Time
	declined                    bool
}

func (s *chatState) due(now time.Time) bool {
	return s.first != "" && s.offered == "" && !s.declined && !s.Agent && !now.Before(s.waiting.Add(chatWait))
}

// Replay trusted thread events in order. A human response takes over even if a
// delayed bot reply arrives later. A regular message can never grant consent.
func (c SupportConfig) replay(posts []chatPost, viewer string) chatState {
	s := chatState{Lines: []chatLine{}}
	for _, p := range posts {
		author := ""
		switch p.User {
		case c.OwnerID:
			s = chatState{Lines: s.Lines}
			author = "owner"
		case c.AgentID:
			if s.Agent {
				author = "assistant"
			}
		case c.RelayID:
			author = s.apply(p)
			if author == "customer" {
				p.Message = strings.TrimPrefix(p.Message, "@"+c.AgentName+" ")
				p.Message = strings.ReplaceAll(p.Message, "@\u200b", "@")
			}
		}
		if author != "" {
			s.Lines = append(s.Lines, chatLine{author, p.Message})
		}
	}
	if viewer == s.actor && viewer != "" {
		s.Offer = s.offered
	} else if viewer != "" {
		s.Agent = false
	}
	return s
}

func (s *chatState) apply(p chatPost) string {
	action, _ := p.Props["portal_action"].(string)
	actor, _ := p.Props["portal_actor"].(string)
	ref, _ := p.Props["portal_ref"].(string)
	switch action {
	case "message":
		if s.first == "" {
			s.first, s.actor, s.waiting = p.ID, actor, time.UnixMilli(p.Created)
			s.lang, _ = p.Props["portal_lang"].(string)
		}
		return "customer"
	case "offer":
		if s.first != "" && ref == s.first && s.offered == "" && !s.declined && !s.Agent {
			s.offered = p.ID
			return "assistant"
		}
	case "accept", "decline":
		if actor == s.actor && ref != "" && ref == s.offered {
			s.offered, s.Agent, s.declined = "", action == "accept", action == "decline"
			return "customer"
		}
	case "stop":
		if s.Agent && actor == s.actor {
			s.Agent, s.declined = false, true
			return "customer"
		}
	}
	return ""
}

func (c SupportConfig) notice(now time.Time, lang string) string {
	estimate := "I don’t have a confirmed return time yet."
	if lang == "da" {
		estimate = "Jeg ved endnu ikke, hvornår han er tilbage."
	}
	if c.ReturnAt.After(now) {
		when := c.ReturnAt.Format("2 Jan 2006 15:04 MST")
		estimate = "He expects to be back on " + when + "."
		if lang == "da" {
			estimate = "Han forventer at være tilbage " + c.ReturnAt.Format("02.01.2006 kl. 15:04 MST") + "."
		}
	}
	if lang == "da" {
		return "Jeg er AI-assistenten. Nikolai er ikke tilgængelig lige nu. " + estimate + " Må jeg hjælpe dig i stedet?"
	}
	return "I’m the AI assistant. Nikolai is unavailable right now. " + estimate + " May I help you instead?"
}

func (c SupportConfig) api(ctx context.Context, method, path string, body []byte, result any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.Origin+"/api/v4/"+path, bytes.NewReader(body))
	if err != nil {
		return errChat
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	res, err := client.Do(req)
	if err != nil {
		return errChat
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return errChat
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil || json.Unmarshal(data, result) != nil {
		return errChat
	}
	return nil
}

func (c SupportConfig) read(ctx context.Context, t SupportThread) ([]chatPost, error) {
	var list struct {
		Posts map[string]chatPost `json:"posts"`
		Next  string              `json:"next_post_id"`
	}
	if err := c.api(ctx, http.MethodGet, "posts/"+t.Root+"/thread", nil, &list); err != nil {
		return nil, err
	}
	root := list.Posts[t.Root]
	if root.ID != t.Root || root.Channel != t.Channel || root.Deleted != 0 || root.Root != "" || list.Next != "" {
		return nil, errChat
	}
	posts := make([]chatPost, 0, len(list.Posts))
	for _, p := range list.Posts {
		if p.Channel == t.Channel && p.Root == t.Root && p.Deleted == 0 && p.Created > 0 {
			posts = append(posts, p)
		}
	}
	slices.SortFunc(posts, func(a, b chatPost) int {
		if a.Created == b.Created {
			return strings.Compare(a.ID, b.ID)
		}
		if a.Created < b.Created {
			return -1
		}
		return 1
	})
	return posts, nil
}

func (c SupportConfig) post(ctx context.Context, t SupportThread, p chatPost) error {
	p.Channel, p.Root = t.Channel, t.Root
	data, err := json.Marshal(p)
	if err != nil {
		return errChat
	}
	var saved chatPost
	if c.api(ctx, http.MethodPost, "posts", data, &saved) != nil ||
		saved.Channel != t.Channel || saved.Root != t.Root || saved.User != c.RelayID {
		return errChat
	}
	return nil
}

// chatBinding is a stale-tab guard. Authorization always uses a fresh membership.
func chatBinding(client, incarnation string, t SupportThread) string {
	digest := sha256.Sum256([]byte(client + "\x00" + incarnation + "\x00" + t.Root))
	return hex.EncodeToString(digest[:])
}
