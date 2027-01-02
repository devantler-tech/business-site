package identity

// cspell:words automatisk offentliggørelse undos

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

const pausePaceTest = `INSERT INTO portal_charge_reversals(order_id,period,reason,reference)
 SELECT order_id,period,'disputed','du_fixture_pause' FROM portal_order_charges WHERE period<>'acceptance'`

func TestAutomaticLeaseDeliveryUndoWhenUnpaid(t *testing.T) {
	r, p := newSuggestion(t)
	first := automaticSuggestion(t, r, p)
	second := publishAutomatic(t, r, p, "contrast")
	fixtureExec(t, r.owner, pausePaceTest)
	for _, change := range []int64{second, first} {
		panel := suggestionState(t, r, p)
		if panel.Paid || panel.Automatic || panel.AutoStopped {
			t.Fatal("expected a temporary interruption of payment")
		}
		suggestionChoice(t, r, p, panel.Event, "undo", strconv.FormatInt(change, 10))
	}
	if !suggestionState(t, r, p).AutoStopped {
		t.Error("two undos were not recorded while unpaid")
	}
	fixtureExec(t, r.owner, `DELETE FROM portal_charge_reversals WHERE reference='du_fixture_pause'`)
	panel := suggestionState(t, r, p)
	if !panel.Paid || !panel.Enabled || !panel.AutoStopped || panel.Automatic {
		t.Fatal("payment restored a choice stopped by two undos")
	}
}

// There is no website left to change once hosting has ended.
func TestAutomaticLeaseUndoIsOfferedDuringHosting(t *testing.T) {
	r, p := newSuggestion(t)
	automaticSuggestion(t, r, p)
	suggestionCustomer(r.browserFixture, p)
	offered := func() bool {
		section := suggestionSection(t, r.browserFixture, progressCustomerPath, "en")
		if !strings.Contains(section, "This suggestion went live automatically.") {
			t.Fatal("the published suggestion is missing")
		}
		return strings.Contains(section, `value="undo"`)
	}
	if !offered() {
		t.Fatal("undo is missing during hosting")
	}
	fixtureExec(t, r.owner, `INSERT INTO portal_order_ends(order_id,last_month,source) SELECT id,date_trunc('month',now())-interval '1 month','stripe' FROM portal_orders`)
	if offered() {
		t.Fatal("undo is offered after hosting ended")
	}
}

func TestAPausedAutomaticChoiceStaysVisible(t *testing.T) {
	r, p := newSuggestion(t)
	b := r.browserFixture
	m := mailFixture(t, b)
	enableAutomatic(t, r, p)
	automaticBuild(t, r, "menu")
	if !suggestionState(t, r, p).Automatic {
		t.Fatal("missing initial permission")
	}
	suggestionCustomer(b, p)
	setEligibilityFlags(t, b, suggestionFlags())
	r.idle(t, "automatic publishing paused")
	if len(deliverFixtureMail(t, b, m)) != 0 {
		t.Error("a paused automatic preview sent a request for approval")
	}
	for lang, paused := range map[string]string{
		"en": "Automatic publishing is paused.",
		"da": "Automatisk offentliggørelse er sat på pause.",
	} {
		page := suggestionSection(t, b, progressCustomerPath, lang)
		if !strings.Contains(page, paused) || !strings.Contains(page, `value="ask"`) ||
			strings.Contains(page, `value="accept"`) || strings.Contains(page, "only goes live if you say yes") {
			t.Errorf("a temporary pause appeared to cancel advance approval in %s", lang)
		}
	}
	setEligibilityFlags(t, b, automaticFlags())
	if item := suggestionState(t, r, p).Items[0]; item.State != "automatic" {
		t.Fatal("a temporary pause changed the customer's grant")
	}
	setEligibilityFlags(t, b, suggestionFlags())
	page := suggestionSection(t, b, progressCustomerPath, "en")
	postSuggestionForm(t, b, suggestionForm(t, page, "ask"), http.StatusSeeOther)
	if sent := deliverFixtureMail(t, b, m); len(sent) != 1 || !strings.HasPrefix(sent[0].ID, "suggestion-") {
		t.Fatal("expected a single approval request after the customer opted out")
	}
	setEligibilityFlags(t, b, automaticFlags())
	r.idle(t, "customer opted out while paused")
	if item := suggestionState(t, r, p).Items[0]; item.State != "ready" {
		t.Fatal("restoring the switch overrode the customer's decision")
	}
}

func TestAnUnpaidMonthSuspendsAutomaticPublishing(t *testing.T) {
	r, p := newSuggestion(t)
	b := r.browserFixture
	enableAutomatic(t, r, p)
	automaticBuild(t, r, "menu")
	suggestionCustomer(b, p)
	fixtureExec(t, r.owner, pausePaceTest)
	page := suggestionSection(t, b, progressCustomerPath, "en")
	if !strings.Contains(page, "Automatic publishing is paused.") || strings.Contains(page, "only goes live if you say yes") {
		t.Fatal("a payment gap appeared to cancel advance approval")
	}
	postSuggestionForm(t, b, suggestionForm(t, page, "ask"), http.StatusSeeOther)
	fixtureExec(t, r.owner, `DELETE FROM portal_charge_reversals WHERE reference='du_fixture_pause'`)
	if panel := suggestionState(t, r, p); !panel.Paid || panel.Automatic || panel.Items[0].State != "ready" {
		t.Fatal("payment restored a cancelled choice")
	}
}
