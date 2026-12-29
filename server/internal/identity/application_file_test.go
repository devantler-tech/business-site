package identity

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const khoistApplicationFile = `# What KHoist runs with us
applications:
  - key: khoist-documentation
    title: KHoist documentation
    product: website
    address: https://khoist.devantler.tech/
    pace: pace-slow
`

func TestAnApplicationFileNamesWhatItsRepositoryHolds(t *testing.T) {
	const second = `  - key: guide
    title: "  Guide: the short one "
    product: app
    address: https://guide.example.test:8443/start
`
	got, err := parseApplicationFile("devantler-tech/khoist", []byte(khoistApplicationFile+second))
	if err != nil {
		t.Fatal(err)
	}
	// The first one is what the portal registers from its own list today.
	want := []internalApplication{internalApplications[0], {Key: "guide", Title: "Guide: the short one", Product: "app",
		Address: "https://guide.example.test:8443/start", Repository: "devantler-tech/khoist"}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if none, err := parseApplicationFile("devantler-tech/khoist", []byte("applications: []\n")); err != nil || len(none) != 0 {
		t.Fatalf("an empty list gave %v, %v", none, err)
	}
}

func TestAnApplicationFileWithAMistakeRegistersNothing(t *testing.T) {
	change := func(from, to string) string {
		if strings.Count(khoistApplicationFile, from) != 1 {
			t.Fatalf("the example has no single %q", from)
		}
		return strings.Replace(khoistApplicationFile, from, to, 1)
	}
	var many strings.Builder
	many.WriteString("applications:\n")
	for i := range maxApplicationsPerFile + 1 {
		fmt.Fprintf(&many, "  - {key: a%d, title: A, product: app, address: https://a.example.test/}\n", i)
	}
	_, entry, _ := strings.Cut(khoistApplicationFile, "applications:\n")
	for name, c := range map[string]struct{ file, want string }{
		"empty":                {"", "not valid YAML"},
		"broken":               {"applications: [PRIVATE", "not valid YAML"},
		"too large":            {khoistApplicationFile + strings.Repeat("#", maxApplicationFile), "too large"},
		"a second document":    {khoistApplicationFile + "---\napplications: []\n", "one YAML document"},
		"a list":               {"- PRIVATE\n", "one list named applications"},
		"no list":              {"applications:\n", "one list named applications"},
		"another list":         {khoistApplicationFile + "PRIVATE: []\n", "one list named applications"},
		"too many":             {many.String(), "more than 20 applications"},
		"text as an entry":     {"applications:\n  - PRIVATE\n", "line 2: an application must have named fields"},
		"an unknown field":     {change("    pace:", "    PRIVATE: x\n    pace:"), "line 7: this field is not known"},
		"a merged entry":       {"applications:\n  - &a {key: a}\n  - <<: *a\n", "line 2: the application has no title"},
		"a merge key":          {change("    pace:", "    <<: {}\n    pace:"), "line 7: this field is not known"},
		"a field twice":        {change("    pace:", "    title: PRIVATE\n    pace:"), "line 7: title is there twice"},
		"a missing field":      {change("    product: website\n", ""), "line 3: the application has no product"},
		"a number":             {change("KHoist documentation", "2027"), "line 4: title must be a text"},
		"nothing":              {change("pace-slow", ""), "line 7: pace must be a text"},
		"a reference":          {change("title: KHoist documentation\n    product: website", "title: &x KHoist\n    product: *x"), "line 5: product must be a text"},
		"a list as a value":    {change("website", "[website]"), "line 5: product must be a text"},
		"the same key twice":   {khoistApplicationFile + entry, "line 8: another application in this file has the same key"},
		"a key with capitals":  {change("khoist-documentation", "PRIVATE"), "line 3: key must be"},
		"a key with a hyphen":  {change("khoist-documentation", "khoist-"), "line 3: key must be"},
		"a long key":           {change("khoist-documentation", strings.Repeat("a", 65)), "line 3: key must be"},
		"a long title":         {change("KHoist documentation", strings.Repeat("æ", 121)), "line 3: title must be"},
		"a title in two lines": {change("KHoist documentation", `"PRIVATE\nline"`), "line 3: title must be"},
		"another product":      {change("website", "PRIVATE"), "line 3: product is not one"},
		"an add-on as Pace":    {change("pace-slow", "seo"), "line 3: pace is not one"},
		"another Pace":         {change("pace-slow", "PRIVATE"), "line 3: pace is not one"},
		"plain http":           {change("https://", "http://"), "line 3: address must be"},
		"a local address":      {change("khoist.devantler.tech", "localhost"), "line 3: address must be"},
		"a login":              {change("https://", "https://PRIVATE:x@"), "line 3: address must be"},
		"a query":              {change("devantler.tech/", "devantler.tech/?PRIVATE"), "line 3: address must be"},
		"a fragment":           {change("devantler.tech/", "devantler.tech/#PRIVATE"), "line 3: address must be"},
		"a long address":       {change("devantler.tech/", "devantler.tech/"+strings.Repeat("a", 200)), "line 3: address must be"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseApplicationFile("devantler-tech/khoist", []byte(c.file))
			if err == nil || got != nil {
				t.Fatalf("it was accepted: %+v", got)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("the error is %q, want %q", err, c.want)
			}
			if strings.Contains(err.Error(), "PRIVATE") {
				t.Errorf("the error repeats the file: %q", err)
			}
		})
	}
}
