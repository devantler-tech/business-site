// Package enquiries counts old enquiries in the business mailbox (#1804). It only asks for
// the list of folders and for the headers of messages, never for a text or an attachment,
// and it has no way to change, move or delete anything.
package enquiries

// cspell:words jmap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"
)

// ErrMailbox is the only error, so no address, subject or server reply can reach a log.
var ErrMailbox = errors.New("the mailbox could not be read")

const (
	mailCapability = "urn:ietf:params:jmap:mail"
	pageSize       = 250
	maxMessages    = 50_000
	maxReply       = 8 << 20
	readAttempts   = 3
)

// errChanged means that the mailbox changed while it was read, so the pages may not fit together.
var errChanged = errors.New("the mailbox changed")

// Mailbox is a sign-in to one JMAP mailbox. It needs read access to mail and nothing else.
type Mailbox struct {
	Origin   string `json:"origin"`   // https://mail.example.com
	Address  string `json:"address"`  // our own address; everyone at its domain counts as us
	Username string `json:"username"` // the sign-in name, which may differ from the address
	Password string `json:"password"`
}

type address struct {
	Email string `json:"email"`
}

// message holds the headers that decide what a conversation is. Nothing of it is ever shown.
type message struct {
	ID          string          `json:"id"`
	Thread      string          `json:"threadId"`
	Folders     map[string]bool `json:"mailboxIds"`
	Received    time.Time       `json:"receivedAt"`
	From        []address       `json:"from"`
	To          []address       `json:"to"`
	Cc          []address       `json:"cc"`
	Bcc         []address       `json:"bcc"`
	ReplyTo     []address       `json:"replyTo"`
	Subject     string          `json:"subject"`
	List        *string         `json:"header:List-Id:asText"`
	Unsubscribe *string         `json:"header:List-Unsubscribe:asText"`
	Automatic   *string         `json:"header:Auto-Submitted:asText"`
}

var messageProperties = []string{
	"id", "threadId", "mailboxIds", "receivedAt", "from", "to", "cc", "bcc", "replyTo", "subject",
	"header:List-Id:asText", "header:List-Unsubscribe:asText", "header:Auto-Submitted:asText",
}

type call [3]any

func (m Mailbox) valid() bool {
	origin, err := url.Parse(m.Origin)
	own, addressErr := mail.ParseAddress(m.Address)
	return err == nil && origin.Scheme == "https" && origin.Host != "" && origin.String() == "https://"+origin.Host &&
		addressErr == nil && own.Address == m.Address && m.Username != "" && m.Password != ""
}

// read returns every message and the role of each folder. A mailbox that changes while it is
// read is read again, so that a new message never makes another one go missing.
func (m Mailbox) read(ctx context.Context, client *http.Client) ([]message, map[string]string, error) {
	if !m.valid() || client == nil {
		return nil, nil, ErrMailbox
	}
	confined := *client
	confined.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	account, err := m.account(ctx, &confined)
	if err != nil {
		return nil, nil, ErrMailbox
	}
	for range readAttempts {
		messages, folders, err := m.snapshot(ctx, &confined, account)
		if err == nil {
			return messages, folders, nil
		}
		if !errors.Is(err, errChanged) {
			break
		}
	}
	return nil, nil, ErrMailbox
}

func (m Mailbox) account(ctx context.Context, client *http.Client) (string, error) {
	var session struct {
		Primary map[string]string `json:"primaryAccounts"`
	}
	if err := m.send(ctx, client, http.MethodGet, "/jmap/session", nil, &session); err != nil {
		return "", err
	}
	account := session.Primary[mailCapability]
	if account == "" {
		return "", ErrMailbox
	}
	return account, nil
}

func (m Mailbox) snapshot(ctx context.Context, client *http.Client, account string) ([]message, map[string]string, error) {
	folders, err := m.folders(ctx, client, account)
	if err != nil {
		return nil, nil, err
	}
	var messages []message
	seen, state := map[string]bool{}, ""
	for {
		page, current, total, err := m.page(ctx, client, account, len(messages))
		if err != nil {
			return nil, nil, err
		}
		if total > maxMessages {
			return nil, nil, ErrMailbox
		}
		if state == "" {
			state = current
		}
		if current != state {
			return nil, nil, errChanged
		}
		for _, received := range page {
			if seen[received.ID] {
				return nil, nil, errChanged
			}
			seen[received.ID] = true
			messages = append(messages, received)
		}
		if len(messages) == total {
			return messages, folders, nil
		}
		if len(page) == 0 || len(messages) > total {
			return nil, nil, errChanged
		}
	}
}

func (m Mailbox) folders(ctx context.Context, client *http.Client, account string) (map[string]string, error) {
	var reply struct {
		List []struct {
			ID   string  `json:"id"`
			Role *string `json:"role"`
		} `json:"list"`
	}
	calls := []call{{"Mailbox/get", map[string]any{"accountId": account, "ids": nil, "properties": []string{"id", "role"}}, "folders"}}
	if err := m.ask(ctx, client, calls, &reply); err != nil || len(reply.List) == 0 {
		return nil, ErrMailbox
	}
	folders := map[string]string{}
	for _, folder := range reply.List {
		if folder.ID == "" {
			return nil, ErrMailbox
		}
		folders[folder.ID] = ""
		if folder.Role != nil {
			folders[folder.ID] = *folder.Role
		}
	}
	return folders, nil
}

func (m Mailbox) page(ctx context.Context, client *http.Client, account string, position int) ([]message, string, int, error) {
	var query struct {
		State string   `json:"queryState"`
		IDs   []string `json:"ids"`
		Total *int     `json:"total"`
	}
	var got struct {
		List []message `json:"list"`
	}
	calls := []call{
		{"Email/query", map[string]any{
			"accountId": account, "position": position, "limit": pageSize, "calculateTotal": true,
			"sort": []any{map[string]any{"property": "receivedAt", "isAscending": true}},
		}, "query"},
		{"Email/get", map[string]any{
			"accountId": account, "properties": messageProperties,
			"#ids": map[string]string{"resultOf": "query", "name": "Email/query", "path": "/ids"},
		}, "messages"},
	}
	if err := m.ask(ctx, client, calls, &query, &got); err != nil || query.State == "" || query.Total == nil {
		return nil, "", 0, ErrMailbox
	}
	// A message that disappeared between the two calls must not go unnoticed.
	if len(got.List) != len(query.IDs) {
		return nil, "", 0, errChanged
	}
	for _, received := range got.List {
		if received.ID == "" || received.Thread == "" || received.Received.IsZero() || len(received.Folders) == 0 {
			return nil, "", 0, ErrMailbox
		}
	}
	return got.List, query.State, *query.Total, nil
}

// ask sends the calls and reads one reply for each, in the same order.
func (m Mailbox) ask(ctx context.Context, client *http.Client, calls []call, replies ...any) error {
	body, err := json.Marshal(map[string]any{"using": []string{"urn:ietf:params:jmap:core", mailCapability}, "methodCalls": calls})
	if err != nil {
		return ErrMailbox
	}
	var reply struct {
		Responses [][]json.RawMessage `json:"methodResponses"`
	}
	if err := m.send(ctx, client, http.MethodPost, "/jmap", body, &reply); err != nil || len(reply.Responses) != len(calls) {
		return ErrMailbox
	}
	for index, response := range reply.Responses {
		var name string
		if len(response) != 3 || json.Unmarshal(response[0], &name) != nil || name != calls[index][0] ||
			json.Unmarshal(response[1], replies[index]) != nil {
			return ErrMailbox
		}
	}
	return nil
}

func (m Mailbox) send(ctx context.Context, client *http.Client, method, path string, body []byte, target any) error {
	request, err := http.NewRequestWithContext(ctx, method, m.Origin+path, bytes.NewReader(body))
	if err != nil {
		return ErrMailbox
	}
	request.SetBasicAuth(m.Username, m.Password)
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(request)
	if err != nil {
		return ErrMailbox
	}
	defer func() { _ = response.Body.Close() }() // The reply was read or refused already.
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || response.StatusCode != http.StatusOK {
		return ErrMailbox
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxReply+1))
	if err != nil || len(data) > maxReply || json.Unmarshal(data, target) != nil {
		return ErrMailbox
	}
	return nil
}

func (m Mailbox) ownDomain() string {
	_, domain, _ := strings.Cut(strings.ToLower(m.Address), "@")
	return "@" + domain
}
