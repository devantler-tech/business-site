package identity

import (
	"strings"
	"testing"
)

func TestRepositoryStarterFileRoundTrips(t *testing.T) {
	const repository = "made-up/Customer_Portal"
	const schemaComment = "# yaml-language-server: $schema=https://devantler.tech/schemas/devantler-tech.schema.json\n"
	for _, example := range []struct{ lang, title, product, address string }{
		{"en", `&Launch: [guide] #1`, "website", "https://guide.example.test/start"},
		{"da", `*Klar: Ærø, "klar" #1`, "app", "https://portal.example.test:8443/start"},
	} {
		t.Run(example.lang, func(t *testing.T) {
			file, err := repositoryStarterFile(repository, example.title, example.product, example.address)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(file, schemaComment) {
				t.Fatal("the starter file needs the public schema comment on its first line")
			}
			applications, err := parseApplicationFile(repository, []byte(file))
			want := internalApplication{Key: "customer-portal", Title: example.title, Product: example.product,
				Address: example.address, Repository: repository}
			if err != nil || len(applications) != 1 || applications[0] != want {
				t.Fatalf("starter file read as %+v with error %v, want %+v", applications, err, want)
			}
		})
	}
}

func TestRepositoryStarterFileRejectsInvalidFields(t *testing.T) {
	const repository = "made-up/PRIVATE-repository"
	const title = "Fixture guide"
	const address = "https://guide.example.test/start"
	for _, example := range []struct{ name, title, product, address, problem string }{
		{"missing title", "", "website", address, "the application has no title"},
		{"long title", strings.Repeat("ø", maxApplicationTitle+1), "website", address, "title must be one line"},
		{"multiple lines", "PRIVATE\n---\napplications: []", "website", address, "title must be one line"},
		{"unknown product", title, "PRIVATE", address, "product is not one that the portal sells"},
		{"non-HTTPS address", title, "website", "http://PRIVATE.example.test/start", "address must be a public https address"},
		{"address with a query", title, "website", address + "?PRIVATE=1", "address must be a public https address"},
	} {
		t.Run(example.name, func(t *testing.T) {
			file, err := repositoryStarterFile(repository, example.title, example.product, example.address)
			if file != "" || err == nil || !strings.Contains(err.Error(), example.problem) ||
				strings.Contains(strings.ToLower(err.Error()), "private") {
				t.Fatalf("wanted a safe %q error with no file, got %q and %v", example.problem, file, err)
			}
		})
	}
}

func TestRepositoryStarterFileNormalizesKey(t *testing.T) {
	for _, example := range []struct{ name, repository, key string }{
		{"mixed separators", "MADE-UP/._ADa__shop--2._", "ada-shop-2"},
		{"numeric repository", "MADE-UP/2027", "2027"},
		{"length cap", "MADE-UP/" + strings.Repeat("A", 65), strings.Repeat("a", 64)},
		{"trailing hyphen at length cap", "MADE-UP/" + strings.Repeat("A", 63) + "_B", strings.Repeat("a", 63)},
		{"only separators", "MADE-UP/._-", "application"},
	} {
		t.Run(example.name, func(t *testing.T) {
			file, err := repositoryStarterFile(example.repository, "Fixture", "website", "https://guide.example.test/start")
			if err != nil {
				t.Fatal(err)
			}
			applications, err := parseApplicationFile(example.repository, []byte(file))
			if err != nil || len(applications) != 1 || applications[0].Key != example.key {
				t.Fatalf("starter file read as %+v with error %v, want key %q", applications, err, example.key)
			}
		})
	}
}
