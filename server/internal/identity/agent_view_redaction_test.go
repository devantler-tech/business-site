package identity

import (
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/delivery"
)

// agentViewTextFields lists every field an agent view's page models can render
// text through, keyed by its struct type, and reports fields the redactor
// cannot handle at all.
func agentViewTextFields(t *testing.T) (found, hidden map[reflect.Type][]string) {
	t.Helper()
	found, hidden = map[reflect.Type][]string{}, map[reflect.Type][]string{}
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type, string)
	walk = func(typ reflect.Type, path string) {
		for {
			switch typ.Kind() {
			case reflect.Pointer, reflect.Slice, reflect.Array:
				typ = typ.Elem()
				continue
			case reflect.Map:
				walk(typ.Key(), path+"[key]")
				typ = typ.Elem()
				continue
			case reflect.Func, reflect.Chan, reflect.UnsafePointer:
				t.Errorf("%s is a %s; an agent view cannot redact what it renders", path, typ.Kind())
				return
			}
			break
		}
		if typ.Kind() != reflect.Struct || agentOpaqueTypes[typ] || seen[typ] {
			return
		}
		seen[typ] = true
		for i := range typ.NumField() {
			field := typ.Field(i)
			name := path + "." + field.Name
			if !field.IsExported() && !field.Anonymous {
				if agentHasText(field.Type, map[reflect.Type]bool{}) {
					hidden[typ] = append(hidden[typ], field.Name)
					if agentViewUnexported[typ][field.Name] == 0 {
						t.Errorf("%s is unexported text that agentViewUnexported does not account for; templates reach it only through methods the redactor cannot see", name)
					}
				}
				continue
			}
			if !field.Anonymous && agentFieldHasText(field.Type) {
				found[typ] = append(found[typ], field.Name)
			}
			walk(field.Type, name)
		}
	}
	for _, model := range agentViewModels {
		walk(model, model.Name())
	}
	return found, hidden
}

// agentFieldHasText reports whether a field itself carries text, as opposed to
// a struct whose own fields are classified separately.
func agentFieldHasText(typ reflect.Type) bool {
	for {
		switch typ.Kind() {
		case reflect.String, reflect.Interface:
			return true
		case reflect.Pointer, reflect.Slice, reflect.Array:
			typ = typ.Elem()
		case reflect.Map:
			if agentFieldHasText(typ.Key()) {
				return true
			}
			typ = typ.Elem()
		default:
			return false
		}
	}
}

func TestMachineViewClassifiesEveryPageText(t *testing.T) {
	found, hidden := agentViewTextFields(t)
	for typ, fields := range found {
		for _, name := range fields {
			class, listed := agentViewTexts[typ][name]
			if !listed {
				t.Errorf("%s.%s is page text that is neither redacted nor marked safe for agent views; classify it in agentViewTexts", typ, name)
			} else if class != agentSafe && agentPlaceholders[class] == "" {
				t.Errorf("%s.%s has no placeholder for its class", typ, name)
			}
		}
	}
	for typ, fields := range agentViewTexts {
		for name := range fields {
			if !slices.Contains(found[typ], name) {
				t.Errorf("agentViewTexts names %s.%s, which no agent page model renders as text", typ, name)
			}
		}
	}
	for typ, fields := range agentViewUnexported {
		for name := range fields {
			if !slices.Contains(hidden[typ], name) {
				t.Errorf("agentViewUnexported names %s.%s, which is not unexported text of an agent page model", typ, name)
			}
		}
	}
	// The registry is not the only safeguard: a redacted class must exist
	// for every kind of customer data the decision names.
	for _, class := range []agentText{agentName, agentEmail, agentPhone, agentAddress, agentFreeText} {
		if agentPlaceholders[class] == "" {
			t.Errorf("text class %d has no placeholder", class)
		}
	}
}

func TestMachineViewFailsClosedOnUnknownText(t *testing.T) {
	type futurePage struct {
		pageData
		Note    string
		Records []struct{ Customer string }
	}
	if _, err := redactAgentModel(futurePage{Note: "Ada Fictional"}); err == nil {
		t.Fatal("an unlisted page model rendered for an agent")
	}
	// An unclassified field inside a listed model still renders as a placeholder.
	value := reflect.New(reflect.TypeFor[futurePage]()).Elem()
	value.FieldByName("Note").SetString("Ada Fictional")
	if err := redactAgentValue(value, 0); err != nil {
		t.Fatal(err)
	}
	if got := value.FieldByName("Note").String(); got != agentPlaceholders[agentFreeText] {
		t.Fatalf("unclassified text rendered as %q", got)
	}
	type hidden struct{ note string }
	secret := hidden{note: "Ada Fictional"}
	hiddenValue := reflect.ValueOf(&secret).Elem()
	if err := redactAgentValue(hiddenValue, 0); err == nil {
		t.Fatal("unexported text passed redaction")
	}
	// A value the walk cannot examine refuses the page, even where it is marked safe.
	for name, model := range map[string]any{
		"function":          &struct{ Run func() }{Run: func() {}},
		"channel":           &struct{ Done chan string }{Done: make(chan string)},
		"function in value": &struct{ Any any }{Any: func() {}},
	} {
		if err := redactAgentValue(reflect.ValueOf(model).Elem(), agentSafe); err == nil {
			t.Errorf("a page holding a %s passed redaction", name)
		}
	}
	// A submitted offer form never belongs in a read-only view.
	corrected := triagePageData{OfferCorrection: &offerCorrection{Field: "scope", form: url.Values{"scope": {"Ada Fictional's shop"}}}}
	if _, err := redactAgentModel(corrected); err == nil {
		t.Fatal("a submitted offer form rendered for an agent")
	}
	if _, err := redactAgentModel(triagePageData{OfferCorrection: &offerCorrection{Field: "scope"}}); err != nil {
		t.Fatalf("an empty correction was refused: %v", err)
	}
	if _, err := redactAgentModel(nil); err == nil {
		t.Fatal("a missing page model rendered for an agent")
	}
}

func TestMachineViewRefusesSubmittedDeliveryApproval(t *testing.T) {
	candidate := &workCandidate{Input: workApprovalInput{Key: "fixture-approval"}}
	page := workPageData{Work: workReviewData{Candidate: candidate}}
	if _, err := redactAgentModel(page); err != nil {
		t.Fatalf("a read-only work approval candidate was refused: %v", err)
	}
	candidate.Input.delivery = &delivery.Approval{SummaryEN: agentFixtureText}
	if view, err := redactAgentModel(page); view != nil || err != errAgentRedaction {
		t.Fatal("a submitted delivery approval passed redaction")
	}
}

const agentFixtureText = "Ada Fictional ada@example.test"

// fillAgentFixture puts fictional text into every exported string reachable
// from v, with one element in every slice and map.
func fillAgentFixture(v reflect.Value, depth int) {
	if depth > 12 {
		return
	}
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			v.SetString(agentFixtureText)
		}
	case reflect.Pointer:
		if !v.CanSet() || agentOpaqueTypes[v.Type().Elem()] {
			return
		}
		v.Set(reflect.New(v.Type().Elem()))
		fillAgentFixture(v.Elem(), depth+1)
	case reflect.Slice:
		if !v.CanSet() {
			return
		}
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fillAgentFixture(v.Index(0), depth+1)
	case reflect.Array:
		for i := range v.Len() {
			fillAgentFixture(v.Index(i), depth+1)
		}
	case reflect.Map:
		if !v.CanSet() {
			return
		}
		key := reflect.New(v.Type().Key()).Elem()
		value := reflect.New(v.Type().Elem()).Elem()
		fillAgentFixture(key, depth+1)
		fillAgentFixture(value, depth+1)
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(key, value)
	case reflect.Struct:
		if agentOpaqueTypes[v.Type()] {
			return
		}
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() || v.Type().Field(i).Anonymous {
				fillAgentFixture(v.Field(i), depth+1)
			}
		}
	}
}

// checkAgentRedaction walks a redacted copy and reports text that kept the
// fixture value without being safe, or that lost it while being safe.
func checkAgentRedaction(t *testing.T, v reflect.Value, class agentText, path string) {
	t.Helper()
	switch v.Kind() {
	case reflect.String:
		want := agentFixtureText
		if class != agentSafe {
			want = agentPlaceholders[class]
			if want == "" {
				want = agentPlaceholders[agentFreeText]
			}
		}
		if v.String() != want {
			t.Errorf("%s = %q, want %q", path, v.String(), want)
		}
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			checkAgentRedaction(t, v.Elem(), class, path)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			checkAgentRedaction(t, v.Index(i), class, fmt.Sprintf("%s[%d]", path, i))
		}
	case reflect.Map:
		for entry := v.MapRange(); entry.Next(); {
			checkAgentRedaction(t, entry.Key(), class, path+"[key]")
			checkAgentRedaction(t, entry.Value(), class, path+"[value]")
		}
	case reflect.Struct:
		if agentOpaqueTypes[v.Type()] {
			return
		}
		fields := agentViewTexts[v.Type()]
		for i := range v.NumField() {
			field := v.Type().Field(i)
			if field.IsExported() || field.Anonymous {
				checkAgentRedaction(t, v.Field(i), fields[field.Name], path+"."+field.Name)
			}
		}
	}
}

func TestMachineViewRedactsEveryPageModelWithoutChangingIt(t *testing.T) {
	for _, model := range agentViewModels {
		t.Run(model.Name(), func(t *testing.T) {
			original := reflect.New(model).Elem()
			fillAgentFixture(original, 0)
			before := fmt.Sprintf("%#v", original.Interface())
			redacted, err := redactAgentModel(original.Interface())
			if err != nil {
				t.Fatalf("redact %s: %v", model, err)
			}
			checkAgentRedaction(t, reflect.ValueOf(redacted), 0, model.Name())
			if after := fmt.Sprintf("%#v", original.Interface()); after != before {
				t.Fatal("redaction changed the operator's own page model")
			}
			pointer := reflect.New(model)
			pointer.Elem().Set(original)
			if _, err := redactAgentModel(pointer.Interface()); err != nil {
				t.Fatalf("redact *%s: %v", model, err)
			}
			if strings.Contains(fmt.Sprintf("%#v", pointer.Elem().Interface()), agentPlaceholders[agentName]) {
				t.Fatal("redaction wrote through the page model pointer")
			}
		})
	}
}

func TestMachineViewRedactsPaceNoticeBuyer(t *testing.T) {
	change := orderPaceChange{
		ID:             "pace-change",
		Addon:          "pace-medium",
		NoticeRequired: true,
		Issuer:         "https://identity.example.invalid",
		Subject:        "fixture-buyer",
	}
	page := requestPageData{Order: &projectOrder{PaceChanges: []orderPaceChange{change}}}
	view, err := redactAgentModel(page)
	if err != nil {
		t.Fatal(err)
	}
	got := view.(requestPageData).Order.PaceChanges[0]
	want := change
	want.Issuer = agentPlaceholders[agentIdentifier]
	want.Subject = agentPlaceholders[agentIdentifier]
	if got != want || page.Order.PaceChanges[0] != change {
		t.Fatal("agent view must redact the buyer's identity without changing the Pace notice or its source")
	}
}
