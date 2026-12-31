package identity

// cspell:words regnskabet gendannelse aftalen bilagene projekter hente koden slettet arbejdshistorik ordrer
import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func (w workspaceDeletionProject) Explanation(lang string) string {
	switch w.Reason {
	case "records":
		if w.EligibleOn != nil {
			date := w.EligibleOn.Format(time.DateOnly)
			return auditLabel(lang, "This project was paid for, so bookkeeping needs its records. You can delete it from "+date+".", "Projektet er betalt, så regnskabet skal bruge bilagene. Du kan slette det fra "+date+".")
		}
	case "not-closed":
		return auditLabel(lang, "Close the project first.", "Luk først projektet.")
	case "booking":
		return auditLabel(lang, "Check the booking first.", "Tjek først aftalen.")
	case "payment", "hosting", "agent", "work", "shared", "paused":
		return (projectAction{Result: w.Reason}).Message(lang)
	}
	return auditLabel(lang, "We could not confirm what can be deleted.", "Vi kunne ikke se, hvad der kan slettes.")
}

func (w workspaceDeletionProject) Link(lang string) string {
	return (projectAction{ID: w.ID, Result: w.Reason}).Link(lang)
}

func (b *browser) removeProjects(w http.ResponseWriter, r *http.Request) {
	target := ""
	status, result := b.operatorCall(r, "projects.remove", func(ctx context.Context, _ string) ([]byte, error) {
		actor, ids, _, err := b.projectDecision(ctx, r, "delete")
		if err != nil {
			return nil, err
		}
		tx, err := b.foundation.pool.Begin(ctx)
		if err != nil {
			return nil, err
		}
		defer rollbackProposalWrite(ctx, tx)
		if err := lockDeletion(ctx, tx, ids, ""); err != nil {
			return nil, err
		}
		review, fingerprint, err := b.inspectProjects(ctx, tx, actor.principal, ids, "")
		if err != nil {
			return nil, err
		}
		if len(review) != len(ids) || fingerprint == "" || r.PostForm.Get("confirm") != fingerprint {
			return nil, errOperatorInput
		}
		done := projectDone{Action: "deleted", Count: len(ids)}
		named := sameName(r.PostForm.Get("name"), deletionName(review, "en")) || sameName(r.PostForm.Get("name"), deletionName(review, "da"))
		if !named {
			// Show the dialog again. Nothing was deleted.
			done = projectDone{}
		}
		back, valid := projectReturn(r, done, ids...)
		if !valid {
			return nil, errOperatorInput
		}
		if !b.foundation.triageReady(ctx) {
			return nil, ErrDenied
		}
		if named {
			if err = b.deleteProjects(ctx, tx, projectTokens(review)); err != nil {
				return nil, err
			}
		}
		target = back
		return nil, nil
	})
	if status == http.StatusBadRequest {
		b.render(w, r, status, "project-delete-error", "", "")
		return
	}
	b.writeProjectAction(w, r, status, result, target)
}

// deletionName is what the operator types before a deletion: the project's own name, or for
// several at once the sentence that says how many.
func deletionName(items []workspaceDeletionProject, lang string) string {
	if len(items) == 1 {
		return items[0].Name
	}
	return fmt.Sprintf(auditLabel(lang, "delete %d projects", "slet %d projekter"), len(items))
}

func sameName(typed, name string) bool {
	tidy := func(text string) string { return strings.Join(strings.Fields(text), " ") }
	return tidy(typed) != "" && strings.EqualFold(tidy(typed), tidy(name))
}

func (p *triagePageData) reviewDeletion(items []workspaceDeletionProject, fingerprint string, manual bool) {
	p.Review, p.Fingerprint, p.ManualRecovery = items, fingerprint, manual
}

// DeletionName is the text the dialog asks for.
func (p triagePageData) DeletionName() string { return deletionName(p.Review, p.Lang) }

func projectTokens(items []workspaceDeletionProject) map[string]string {
	selected := make(map[string]string, len(items))
	for _, item := range items {
		selected[item.ID] = item.Token
	}
	return selected
}

func (w workspaceDeletionProject) Summary(lang string) string {
	var parts []string
	for _, part := range []struct {
		count  int
		en, da string
	}{
		{w.Changes, "changes", "ændringer"},
		{w.Messages, "messages", "beskeder"},
		{w.Offers, "proposals and decisions", "tilbud og svar"},
		{w.Files, "files", "filer"},
		{w.Bookings, "bookings", "aftaler"},
		{w.Work, "work records", "arbejdshistorik"},
		{w.Orders, "orders", "ordrer"},
		{w.Other, "other records", "andre oplysninger"},
	} {
		if part.count > 0 {
			parts = append(parts, fmt.Sprintf("%s (%d)", auditLabel(lang, part.en, part.da), part.count))
		}
	}
	if len(parts) == 0 {
		return auditLabel(lang, "Only the project itself is deleted.", "Kun selve projektet bliver slettet.")
	}
	return auditLabel(lang, "This is deleted with it: ", "Det her bliver slettet med: ") + strings.Join(parts, ", ") + "."
}
