package identity

// cspell:words regnskabet gendannelse aftalen bilagene projekter hente koden slettet arbejdshistorik ordrer
import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"time"
)

func (w workspaceDeletionProject) Explanation(lang string) string {
	switch w.Reason {
	case "records":
		if w.EligibleOn != nil {
			date := w.EligibleOn.Format(time.DateOnly)
			return auditLabel(lang, "Keep the records for bookkeeping. Review them from "+date+".", "Gem bilagene til regnskabet. Tjek dem igen fra "+date+".")
		}
	case "not-closed":
		return auditLabel(lang, "Close the project first.", "Luk først projektet.")
	case "collection":
		return auditLabel(lang, "The customer can still collect the code.", "Kunden kan stadig hente koden.")
	case "booking":
		return auditLabel(lang, "Check the booking first.", "Tjek først aftalen.")
	case "payment", "hosting", "work":
		return (projectAction{Result: w.Reason}).Message(lang)
	}
	return auditLabel(lang, "We could not confirm what can be deleted.", "Vi kunne ikke se, hvad der kan slettes.")
}

func (w workspaceDeletionProject) Link(lang string) string {
	return (projectAction{ID: w.ID, Result: w.Reason}).Link(lang)
}

func (b *browser) removeProjects(w http.ResponseWriter, r *http.Request) {
	status, result := b.operatorCall(r, "projects.remove", func(ctx context.Context, client string) ([]byte, error) {
		actor := humanOperatorAuthority(ctx)
		if actor == nil || actor.principal.viewer != nil || !b.foundation.triageReady(ctx) {
			return nil, ErrDenied
		}
		ids, action, ok := projectSelection(r)
		if !ok || (action != "review" && action != "delete") {
			return nil, errOperatorInput
		}
		page := triagePageData{pageData: b.operatorData(r, "triage", client)}
		page.Title = page.Words("Check what will be deleted", "Tjek hvad der bliver slettet")
		tx, err := b.foundation.pool.Begin(ctx)
		if err != nil {
			return nil, err
		}
		defer rollbackProposalWrite(ctx, tx)
		page.Review, page.Fingerprint, err = b.inspectProjects(ctx, tx, actor.principal, ids, "")
		if err != nil {
			return nil, err
		}
		if len(page.Review) != len(ids) {
			return nil, errOperatorInput
		}
		page.ManualRecovery = b.foundation.customerDeletionJournal == nil
		if action == "delete" {
			if page.Fingerprint == "" || r.PostForm.Get("confirm") != page.Fingerprint {
				return nil, errOperatorInput
			}
			selected := make(map[string]string, len(ids))
			for _, item := range page.Review {
				selected[item.ID] = item.Token
			}
			if !b.foundation.triageReady(ctx) {
				return nil, ErrDenied
			}
			if err = b.deleteProjects(ctx, tx, selected); err != nil {
				return nil, err
			}
			page.Deleted = true
			page.Title = page.Words("Deletion complete", "Sletning udført")
		}
		var out bytes.Buffer
		err = b.templates().ExecuteTemplate(&out, "triage.html", page)
		return out.Bytes(), err
	})
	b.writeOperatorActionPage(w, r, status, result)
}

func (w workspaceDeletionProject) Summary(lang string) string {
	format := auditLabel(lang,
		"Changes %d, messages %d, proposals and decisions %d, files %d, bookings %d, work records %d, orders %d, other records %d.",
		"Ændringer %d, beskeder %d, tilbud og svar %d, filer %d, aftaler %d, arbejdshistorik %d, ordrer %d, andre oplysninger %d.")
	return fmt.Sprintf(format, w.Changes, w.Messages, w.Offers, w.Files, w.Bookings, w.Work, w.Orders, w.Other)
}
