// cspell:words hashtextextended

package identity

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

func (b *browser) supportAccess(ctx context.Context) (SupportConfig, string, string) {
	var empty SupportConfig
	if b.agentView || b.sessions == nil || inCompanyWorkspace(ctx) {
		return empty, "", ""
	}
	c, ok := b.foundation.chatConfig(ctx)
	if !ok {
		return empty, "", ""
	}
	p := b.principal(ctx)
	if p.membershipIncarnation == "" || p.viewer != nil {
		return empty, "", ""
	}
	client, role, err := b.foundation.membership(ctx, p)
	thread, mapped := c.Workspaces[client]
	if err != nil || role != "client" || !mapped {
		return empty, "", ""
	}
	return c, client, chatBinding(client, p.membershipIncarnation, thread)
}

// Use the existing portal database for mutual exclusion only. Mattermost holds
// the conversation and the offer receipt, so restarts need no timer recovery.
func (s *Foundation) withChatLock(ctx context.Context, t SupportThread, run func() error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errChat
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var acquired bool
	if tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended($1, 0))", "support:"+t.Root).Scan(&acquired) != nil || !acquired {
		return errChat
	}
	return run()
}

func (b *browser) supportChat(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	c, client, actor := b.supportAccess(ctx)
	if actor == "" || actor != r.Header.Get("X-Chat-Workspace") {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	t := c.Workspaces[client]
	current := func() bool {
		now, workspace, binding := b.supportAccess(ctx)
		return binding == actor && workspace == client && now.Origin == c.Origin && now.Workspaces[workspace] == t
	}
	if r.Method == http.MethodPost {
		err := b.foundation.withChatLock(ctx, t, func() error {
			posts, err := c.read(ctx, t)
			if err != nil || !current() {
				return errChat
			}
			nonce := r.PostFormValue("nonce")
			if !chatNonce.MatchString(nonce) {
				return errChat
			}
			for _, post := range posts {
				if post.User == c.RelayID && post.Props["portal_nonce"] == nonce && post.Props["portal_actor"] == actor {
					return nil
				}
			}
			state := c.replay(posts, actor)
			action, ref := r.PostFormValue("action"), r.PostFormValue("offer")
			message, ok := c.compose(state, action, ref, r.PostFormValue("text"), language(r))
			if !ok {
				return errChat
			}
			return c.post(ctx, t, chatPost{Message: message, Props: map[string]any{
				"portal_action": action, "portal_actor": actor, "portal_nonce": nonce,
				"portal_ref": ref, "portal_lang": language(r),
			}})
		})
		if err != nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	posts, err := c.read(ctx, t)
	if err != nil || !current() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(c.replay(posts, actor))
}

func (c SupportConfig) compose(s chatState, action, ref, text, lang string) (string, bool) {
	words := func(en, da string) string {
		if lang == "da" {
			return da
		}
		return en
	}
	switch action {
	case "message":
		text = strings.TrimSpace(text)
		if text == "" || !utf8.ValidString(text) || len(text) > 2000 {
			return "", false
		}
		// Customer text cannot mention a bot. Only a consenting member can.
		text = strings.ReplaceAll(text, "@", "@\u200b")
		if s.Agent {
			text = "@" + c.AgentName + " " + text
		}
		return text, true
	case "stop":
		return words("I’ll wait for Nikolai.", "Jeg venter på Nikolai."), s.Agent
	case "accept", "decline":
		if ref == "" || ref != s.Offer {
			return "", false
		}
		if action == "accept" {
			return "@" + c.AgentName + words(" Yes, please help me.", " Ja tak, hjælp mig."), true
		}
		return words("I’ll wait for Nikolai.", "Jeg venter på Nikolai."), true
	default:
		return "", false
	}
}

// RunSupportChat checks each configured support thread independently of the
// browser. It never calls a model to check availability or to send an offer.
func (s *Foundation) RunSupportChat(ctx context.Context, _ time.Duration) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c, ok := s.chatConfig(ctx)
			if !ok {
				continue
			}
			for client, t := range c.Workspaces {
				if ctx.Err() != nil {
					return
				}
				s.checkSupportThread(ctx, client, c, t)
			}
		}
	}
}

func (s *Foundation) checkSupportThread(parent context.Context, client string, c SupportConfig, t SupportThread) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	_ = s.withChatLock(ctx, t, func() error {
		posts, err := c.read(ctx, t)
		if err != nil {
			return err
		}
		state := c.replay(posts, "")
		now := time.Now()
		if !state.due(now) {
			return nil
		}
		current, ok := s.chatConfig(ctx)
		if !ok || current.Workspaces[client] != t || current.Origin != c.Origin ||
			current.OwnerID != c.OwnerID || current.RelayID != c.RelayID {
			return errChat
		}
		return current.post(ctx, t, chatPost{
			Message: current.notice(now, state.lang),
			Props:   map[string]any{"portal_action": "offer", "portal_ref": state.first},
		})
	})
}
