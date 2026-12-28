package enquiries

// cspell:words blåbærgård blbrgrd fxadh Forespørgsel Regnskab besked emne jmap Vaner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2027, time.July, 15, 5, 0, 0, 0, time.UTC)

// These are the last moment that is six months ago, and the first that is not.
var (
	justOver  = now.AddDate(0, -6, 0)
	justUnder = justOver.Add(time.Second)
)

const (
	us      = "ned@devantler.tech"
	visitor = "visitor@example.com"
	draft   = "Forespørgsel om webapp til fast pris"
)

type mailFixture struct {
	thread, folder, from, to, subject string
	at                                time.Time
	header                            string
}

// mailServer answers like the mail server for one made-up mailbox. It refuses every method
// that is not on its short list, so a program that tried to change something would fail.
type mailServer struct {
	mails   []mailFixture
	state   int
	methods map[string]bool
	reply   func(method string, args map[string]any, result map[string]any)
	status  int
}

func (s *mailServer) serve(t *testing.T) (*http.Client, Mailbox) {
	t.Helper()
	server := httptest.NewTLSServer(s)
	t.Cleanup(server.Close)
	return server.Client(), Mailbox{Origin: server.URL, Address: us, Username: "reader", Password: "made-up"}
}

func (s *mailServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if name, password, _ := r.BasicAuth(); name != "reader" || password != "made-up" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if s.status != 0 {
		w.WriteHeader(s.status)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/jmap/session" {
		_, _ = w.Write([]byte(`{"primaryAccounts":{"urn:ietf:params:jmap:mail":"a1"}}`))
		return
	}
	var request struct {
		Calls [][]json.RawMessage `json:"methodCalls"`
	}
	if r.Method != http.MethodPost || r.URL.Path != "/jmap" || json.NewDecoder(r.Body).Decode(&request) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	position := 0
	responses := []any{}
	for _, call := range request.Calls {
		var method, id string
		var args map[string]any
		_, _, _ = json.Unmarshal(call[0], &method), json.Unmarshal(call[1], &args), json.Unmarshal(call[2], &id)
		if s.methods == nil {
			s.methods = map[string]bool{}
		}
		s.methods[method] = true
		result := s.answer(method, args, &position)
		if s.reply != nil {
			s.reply(method, args, result)
		}
		responses = append(responses, []any{method, result, id})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"methodResponses": responses})
}

func (s *mailServer) answer(method string, args map[string]any, position *int) map[string]any {
	switch method {
	case "Mailbox/get":
		list := []any{map[string]any{"id": "Regnskab", "role": nil}}
		for _, role := range []string{"inbox", "sent", "archive", "trash", "junk", "drafts"} {
			list = append(list, map[string]any{"id": role, "role": role})
		}
		return map[string]any{"list": list}
	case "Email/query":
		start, _ := args["position"].(float64)
		*position = int(start)
		ids := []string{}
		for index := *position; index < min(*position+pageSize, len(s.mails)); index++ {
			ids = append(ids, fmt.Sprint("m", index))
		}
		return map[string]any{"queryState": fmt.Sprint("s", s.state), "ids": ids, "total": len(s.mails)}
	case "Email/get":
		list := []any{}
		for index := *position; index < min(*position+pageSize, len(s.mails)); index++ {
			list = append(list, s.mails[index].json(index))
		}
		return map[string]any{"list": list}
	default:
		return map[string]any{"type": "forbidden"}
	}
}

func (m mailFixture) json(index int) map[string]any {
	folder := m.folder
	if folder == "" {
		folder = "inbox"
	}
	thread := m.thread
	if thread == "" {
		thread = fmt.Sprint("t", index)
	}
	result := map[string]any{
		"id": fmt.Sprint("m", index), "threadId": thread, "mailboxIds": map[string]bool{folder: true},
		"receivedAt": m.at.Format(time.RFC3339), "from": []any{map[string]string{"name": "Fixture", "email": m.from}},
		"to": []any{map[string]string{"email": m.to}}, "cc": nil, "replyTo": nil, "subject": m.subject,
	}
	if name, value, found := strings.Cut(m.header, "="); found {
		if name == "replyTo" || name == "bcc" {
			result[name] = []any{map[string]string{"email": value}}
		} else {
			result["header:"+name+":asText"] = value
		}
	}
	return result
}

func enquiry(at time.Time) mailFixture {
	return mailFixture{from: visitor, to: us, subject: draft, at: at}
}

func answerTo(first mailFixture, from, to string, at time.Time) mailFixture {
	return mailFixture{thread: first.thread, from: from, to: to, subject: "SV: " + first.subject, at: at}
}

func TestCountTellsOldEnquiriesFromOtherMail(t *testing.T) {
	t.Parallel()
	threaded := enquiry(justOver.AddDate(0, -1, 0))
	threaded.thread = "talk"
	supplier := mailFixture{from: "invoice@supplier.example", to: us, subject: "Invoice 187", at: justOver}
	for name, test := range map[string]struct {
		mails       []mailFixture
		known       Known
		old, unsure int
	}{
		"empty mailbox":              {},
		"just over six months":       {mails: []mailFixture{enquiry(justOver)}, old: 1},
		"just under six months":      {mails: []mailFixture{enquiry(justUnder)}},
		"a later answer from us":     {mails: []mailFixture{threaded, answerTo(threaded, us, visitor, justUnder)}},
		"a later answer from them":   {mails: []mailFixture{threaded, answerTo(threaded, visitor, us, justUnder)}},
		"an answer that is old too":  {mails: []mailFixture{threaded, answerTo(threaded, us, visitor, justOver)}, old: 1},
		"a newer other conversation": {mails: []mailFixture{enquiry(justOver), {from: "Visitor@Example.com", to: us, subject: "Hej igen", at: justUnder}}},
		"a deleted enquiry":          {mails: []mailFixture{{folder: "trash", from: visitor, to: us, subject: draft, at: justOver}}},
		"spam and an unsent draft":   {mails: []mailFixture{{folder: "junk", from: visitor, to: us, subject: draft, at: justOver}, {folder: "drafts", from: us, to: visitor, subject: draft, at: justOver}}},
		"a customer":                 {mails: []mailFixture{enquiry(justOver)}, known: Known{visitor: true}},
		"a customer with Danish letters": {
			mails: []mailFixture{{from: "kontakt@xn--blbrgrd-fxadh.example", to: us, subject: draft, at: justOver}},
			known: Known{"Kontakt@blåbærgård.example": true},
		},
		"one of two spellings agreed": {
			mails: []mailFixture{{from: "kontakt@blåbærgård.example", to: us, subject: draft, at: justOver}},
			known: Known{"kontakt@blåbærgård.example": false, "kontakt@xn--blbrgrd-fxadh.example": true},
		},
		"a newer blind copy": {mails: []mailFixture{
			enquiry(justOver), {from: us, to: "team@other.example", subject: "Nyt", at: justUnder, header: "bcc=" + visitor},
		}},
		"a sign-in but no agreement": {mails: []mailFixture{enquiry(justOver)}, known: Known{visitor: false}, unsure: 1},
		"a filed enquiry":            {mails: []mailFixture{{folder: "Regnskab", from: visitor, to: us, subject: draft, at: justOver}}, unsure: 1},
		"an own subject":             {mails: []mailFixture{{from: visitor, to: us, subject: "Kan du hjælpe?", at: justOver}}, unsure: 1},
		"a supplier":                 {mails: []mailFixture{supplier}, unsure: 1},
		"the contact form": {mails: []mailFixture{
			{from: "no-reply@devantler.tech", to: us, subject: "Ny besked", at: justOver, header: "replyTo=" + visitor},
		}, unsure: 1},
		"our own notes": {mails: []mailFixture{{from: us, to: us, subject: "Husk", at: justOver}}},
		"newsletters and receipts": {mails: []mailFixture{
			{from: "news@shop.example", to: us, subject: "Nyt", at: justOver, header: "List-Unsubscribe=<https://shop.example>"},
			{from: "list@forum.example", to: us, subject: "Nyt", at: justOver, header: "List-Id=<forum.example>"},
			{from: "system@bank.example", to: us, subject: "Kvittering", at: justOver, header: "Auto-Submitted=auto-generated"},
			{from: "no-reply@bank.example", to: us, subject: "Kvittering", at: justOver},
		}},
		"an automatic mail we answered": {mails: []mailFixture{
			{thread: "case", from: "no-reply@bank.example", to: us, subject: "Sag", at: justOver},
			{thread: "case", from: us, to: "no-reply@bank.example", subject: "SV: Sag", at: justOver},
		}, unsure: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := &mailServer{mails: test.mails}
			client, mailbox := server.serve(t)
			report, err := Count(context.Background(), client, mailbox, test.known, now)
			if err != nil || len(report.Old) != test.old || len(report.Unsure) != test.unsure {
				t.Fatalf("got %d old and %d unsure, want %d and %d: %v", len(report.Old), len(report.Unsure), test.old, test.unsure, err)
			}
			for method := range server.methods {
				if !slices.Contains([]string{"Mailbox/get", "Email/query", "Email/get"}, method) {
					t.Errorf("the program called %s", method)
				}
			}
		})
	}
}

func TestReportShowsOnlyNumbersAndDates(t *testing.T) {
	t.Parallel()
	server := &mailServer{mails: []mailFixture{
		enquiry(justOver),
		{from: "other@example.com", to: us, subject: "Privat emne", at: justOver.AddDate(0, -2, 0)},
	}}
	client, mailbox := server.serve(t)
	report, err := Count(context.Background(), client, mailbox, nil, now)
	want := "old-enquiries/v1 checked=2027-07-15\nold 1\nunsure 1\nold-last-contact 2027-01-15\nunsure-last-contact 2026-11-15\n"
	if err != nil || report.String() != want {
		t.Fatalf("got %q, %v", report, err)
	}
	if none := (Report{checked: now}).String(); none != "old-enquiries/v1 checked=2027-07-15\nold 0\nunsure 0\n" {
		t.Fatalf("nothing to delete reads %q", none)
	}
	crowded := Report{checked: now, Old: slices.Repeat([]time.Time{justOver}, 5000), Unsure: slices.Repeat([]time.Time{justOver}, 5000)}
	if text := crowded.String(); len(text) > 4096 || !strings.Contains(text, "old 5000\nunsure 5000\n") || strings.Count(text, " and later\n") != 2 {
		t.Fatalf("a crowded report has %d bytes", len(text))
	}
}

func TestCountReadsEveryPageOfAQuietMailbox(t *testing.T) {
	t.Parallel()
	server := &mailServer{}
	for range 2*pageSize + 1 {
		server.mails = append(server.mails, enquiry(justOver))
	}
	client, mailbox := server.serve(t)
	report, err := Count(context.Background(), client, mailbox, nil, now)
	if err != nil || len(report.Old) != len(server.mails) {
		t.Fatalf("got %d of %d: %v", len(report.Old), len(server.mails), err)
	}

	// One change between two pages starts the reading over. A mailbox that never rests is a failure.
	pages := 0
	server.reply = func(method string, _, _ map[string]any) {
		if method == "Email/get" {
			if pages++; pages == 1 {
				server.state++
			}
		}
	}
	if report, err = Count(context.Background(), client, mailbox, nil, now); err != nil || len(report.Old) != len(server.mails) || pages != 5 {
		t.Fatalf("after a change: %d of %d in %d pages: %v", len(report.Old), len(server.mails), pages, err)
	}
	server.reply = func(string, map[string]any, map[string]any) { server.state++ }
	if _, err = Count(context.Background(), client, mailbox, nil, now); err == nil {
		t.Fatal("a mailbox that keeps changing was counted")
	}
}

func TestCountNeverReportsAFailureAsZero(t *testing.T) {
	t.Parallel()
	remove := func(from, name string) func(string, map[string]any, map[string]any) {
		return func(method string, _, result map[string]any) {
			if method == from {
				delete(result, name)
			}
		}
	}
	for name, server := range map[string]*mailServer{
		"signed out":         {status: http.StatusUnauthorized},
		"moved":              {status: http.StatusTemporaryRedirect},
		"no folders":         {reply: remove("Mailbox/get", "list")},
		"no total":           {reply: remove("Email/query", "total")},
		"no state":           {reply: remove("Email/query", "queryState")},
		"missing messages":   {mails: []mailFixture{enquiry(justOver)}, reply: remove("Email/get", "list")},
		"fewer than counted": {reply: func(_ string, _, result map[string]any) { result["total"] = 1 }},
		"too many":           {reply: func(_ string, _, result map[string]any) { result["total"] = maxMessages + 1 }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, mailbox := server.serve(t)
			if report, err := Count(context.Background(), client, mailbox, nil, now); err == nil {
				t.Fatalf("a failure reads %q", report)
			}
		})
	}
	client, mailbox := (&mailServer{}).serve(t)
	for name, change := range map[string]func(*Mailbox){
		"plain http":     func(m *Mailbox) { m.Origin = strings.Replace(m.Origin, "https:", "http:", 1) },
		"path":           func(m *Mailbox) { m.Origin += "/mail" },
		"no password":    func(m *Mailbox) { m.Password = "" },
		"wrong password": func(m *Mailbox) { m.Password = "other" },
		"no address":     func(m *Mailbox) { m.Address = "devantler.tech" },
	} {
		changed := mailbox
		change(&changed)
		if _, err := Count(context.Background(), client, changed, nil, now); err == nil {
			t.Errorf("%s was admitted", name)
		}
	}
}

// Every email draft on the website has its own subject. A new one must be added to subjects,
// or its enquiries would only be counted as unsure.
func TestSubjectsMatchTheWebsite(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("../../../src/components/business/*.ts")
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`(?m)^\s*(?:subject|\w+Subject): ['"](.+)['"],?$`)
	found := 0
	for _, file := range files {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range pattern.FindAllStringSubmatch(string(source), -1) {
			found++
			if !slices.Contains(subjects, match[1]) {
				t.Errorf("%s has an unknown subject: %s", filepath.Base(file), match[1])
			}
		}
	}
	if found < 10 {
		t.Fatalf("found only %d subjects on the website", found)
	}
}
