package identity

// cspell:words forslag automatisk offentliggjort vælg fortryd ændringen

import (
	"context"
	"strconv"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

type automaticNotice struct {
	requestMail
	Lang, URL string
	Preview   suggestionPreview
}

// A later change of preference cannot hide a change already published.
// Do not send an Undo link after an agent has been asked to undo it.
const publishedSuggestion = `(e.project,e.client_id,e.work_event)=(q.request_id,r.client_id,q.event)
 AND ` + suggestionProjectOpen + ` AND e.state='live' AND e.automatic AND e.preview IS NOT NULL AND e.url<>''
 AND NOT EXISTS (SELECT 1 FROM portal_suggestion_events u WHERE u.reverses=e.work_event)`

func (s *Foundation) sendAutomaticNotices(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	queue := requestMailQueue{
		table: "portal_work_notices", recordSentAt: true,
		outdated: `(q.kind='automatic' AND (` + staleWorkNotice + `
 OR NOT EXISTS (SELECT 1 FROM portal_suggestion_events e WHERE ` + publishedSuggestion + `)))`,
	}
	s.guardApplicationMail(&queue, s.applicationChoices(ctx))
	return sendRequestMails[automaticNotice](ctx, s, conn, m, queue, progressMailBatch, `
 SELECT q.request_id,r.client_id,q.event,coalesce(r.language,'da'),e.url,e.preview
 FROM portal_work_notices q JOIN portal_requests r ON r.id=q.request_id AND q.kind='automatic'
 JOIN portal_suggestion_events e ON `+publishedSuggestion)
}

func (item automaticNotice) mail() requestMail {
	return item.requestMail
}

func (item automaticNotice) message(portal, to string) mail.Message {
	subject := "A suggestion went live automatically"
	what := item.Preview.EN.What
	action := "To undo this change, sign in and choose Undo. An agent will take care of it."
	if item.Lang == "da" {
		subject = "Et forslag er offentliggjort automatisk"
		what = item.Preview.DA.What
		action = "Log ind og vælg Fortryd, hvis du vil fortryde ændringen. En agent tager sig af det."
	}
	event := strconv.FormatInt(item.Event, 10)
	link := portal + "/requests/" + item.Request + "?lang=" + item.Lang + "&change=" + event + "#undo"
	return mail.Message{
		ID: "automatic-" + item.Request + "-" + event, To: to, Subject: subject,
		Body: what + "\n\n" + item.URL + "\n\n" + action + "\n\n" + link + "\n\n" + mailContact(item.Lang) + "\n",
	}
}
