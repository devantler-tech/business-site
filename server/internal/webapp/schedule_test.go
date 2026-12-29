package webapp

import (
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

const (
	firstMoment  = ".scheduled/20270101T080000Z/"
	secondMoment = ".scheduled/20270105T060000Z/"
)

// scheduledFixture adds two later versions to the ordinary site.
func scheduledFixture() fstest.MapFS {
	files := publicFixture()
	files["blog/rss.xml"] = &fstest.MapFile{Data: []byte("old feed")}
	files[firstMoment+"index.html"] = &fstest.MapFile{Data: []byte("<h1>Open</h1>")}
	files[firstMoment+"blog/first/index.html"] = &fstest.MapFile{Data: []byte("<h1>First post</h1>")}
	files[firstMoment+"blog/rss.xml"] = &fstest.MapFile{Data: []byte("first feed")}
	files[secondMoment+"index.html"] = &fstest.MapFile{Data: []byte("<h1>Open</h1>")}
	files[secondMoment+"blog/first/index.html"] = &fstest.MapFile{Data: []byte("<h1>First post</h1>")}
	files[secondMoment+"blog/second/index.html"] = &fstest.MapFile{Data: []byte("<h1>Second post</h1>")}
	files[secondMoment+"blog/rss.xml"] = &fstest.MapFile{Data: []byte("second feed")}
	return files
}

// siteAnswer requests one address from a handler.
func siteAnswer(handler http.Handler, target string) (int, string) {
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w.Code, w.Body.String()
}

func TestScheduledVersionsAppearAtTheirMoment(t *testing.T) {
	a, err := Load(scheduledFixture())
	if err != nil {
		t.Fatal(err)
	}
	var now time.Time
	a.now = func() time.Time { return now }
	// One running handler serves every moment, so nothing restarts in between.
	public := a.Handler(nil)
	hosted := a.HostHandler(nil, Hosts{Public: "devantler.tech", Portal: "portal.devantler.tech"})
	for _, tc := range []struct {
		at, home, feed string
		first, second  int
	}{
		{"2026-12-28T12:00:00Z", "English public site", "old feed", 404, 404},
		{"2027-01-01T07:59:59Z", "English public site", "old feed", 404, 404},
		{"2027-01-01T08:00:00Z", "Open", "first feed", 200, 404},
		{"2027-01-05T06:59:59+01:00", "Open", "first feed", 200, 404},
		{"2027-01-05T07:00:00+01:00", "Open", "second feed", 200, 200},
		{"2030-01-01T00:00:00Z", "Open", "second feed", 200, 200},
	} {
		if now, err = time.Parse(time.RFC3339, tc.at); err != nil {
			t.Fatal(err)
		}
		for name, handler := range map[string]http.Handler{"single host": public, "public host": hosted} {
			if _, body := siteAnswer(handler, "https://devantler.tech/"); !strings.Contains(body, tc.home) {
				t.Errorf("%s at %s: home is %q", name, tc.at, body)
			}
			if _, body := siteAnswer(handler, "https://devantler.tech/blog/rss.xml"); body != tc.feed {
				t.Errorf("%s at %s: feed is %q", name, tc.at, body)
			}
			if code, _ := siteAnswer(handler, "https://devantler.tech/projects/"); code != 200 {
				t.Errorf("%s at %s: an unchanged page answers %d", name, tc.at, code)
			}
			for path, want := range map[string]int{"/blog/first/": tc.first, "/blog/second/": tc.second} {
				if code, _ := siteAnswer(handler, "https://devantler.tech"+path); code != want {
					t.Errorf("%s at %s: %s answers %d, want %d", name, tc.at, path, code, want)
				}
				// Without the slash the address must not reveal a hidden page by redirecting.
				redirected := want
				if want == 200 {
					redirected = http.StatusMovedPermanently
				}
				if code, _ := siteAnswer(handler, "https://devantler.tech"+strings.TrimSuffix(path, "/")); code != redirected {
					t.Errorf("%s at %s: %s without its slash answers %d, want %d", name, tc.at, path, code, redirected)
				}
			}
		}
		// The portal's host sends only visible public pages on to the public host.
		want := http.StatusNotFound
		if tc.first == 200 {
			want = http.StatusFound
		}
		if code, _ := siteAnswer(hosted, "https://portal.devantler.tech/blog/first/"); code != want {
			t.Errorf("portal host at %s answers %d, want %d", tc.at, code, want)
		}
		// The packaged folder itself is never an address.
		for _, path := range []string{"/.scheduled/", "/" + firstMoment, "/" + firstMoment + "index.html", "/" + firstMoment + "blog/first/"} {
			if code, _ := siteAnswer(public, "https://devantler.tech"+path); code != 404 {
				t.Errorf("at %s: %s answers %d", tc.at, path, code)
			}
		}
	}
}

func TestScheduledVersionShowsAfterARestart(t *testing.T) {
	files := publicFixture()
	files[".scheduled/20200101T000000Z/blog/first/index.html"] = &fstest.MapFile{Data: []byte("<h1>First post</h1>")}
	a, err := Load(files)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := siteAnswer(a.Handler(nil), "https://devantler.tech/blog/first/"); code != 200 {
		t.Fatalf("a version whose moment has passed answers %d", code)
	}
}

func TestScheduledPackageRefusals(t *testing.T) {
	for _, name := range []string{
		".scheduled/index.html",
		".scheduled/tomorrow/index.html",
		".scheduled/20270230T080000Z/index.html",
		".scheduled/2027-01-01T08:00:00Z/index.html",
		".scheduled/20270101T080000Z/portal/index.html",
		".scheduled/20270101T080000Z/.scheduled/index.html",
		"blog/.scheduled/20270101T080000Z/index.html",
	} {
		files := publicFixture()
		files[name] = &fstest.MapFile{Data: []byte("<h1>Later</h1>")}
		if _, err := Load(files); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for name, file := range map[string]*fstest.MapFile{
		"private content": {Data: []byte("portal_invoices")},
		"empty page":      {},
		"link":            {Data: []byte("elsewhere"), Mode: fs.ModeSymlink},
	} {
		files := publicFixture()
		files[firstMoment+"index.html"] = file
		if _, err := Load(files); err == nil {
			t.Errorf("a scheduled version with %s was accepted", name)
		}
	}
}

func TestScheduledVersionsAreBoundToTheDigest(t *testing.T) {
	before, err := Load(scheduledFixture())
	if err != nil {
		t.Fatal(err)
	}
	files := scheduledFixture()
	files[".scheduled/20270101T070000Z/index.html"] = files[firstMoment+"index.html"]
	delete(files, firstMoment+"index.html")
	after, err := Load(files)
	if err != nil {
		t.Fatal(err)
	}
	if before.Digest() == after.Digest() {
		t.Fatal("another moment kept the same digest")
	}
}

func TestScheduledVersionsCarryTheCompanyAddress(t *testing.T) {
	source := companyFixture()
	for _, name := range []string{"company/index.html", "da/company/index.html"} {
		source[firstMoment+name] = &fstest.MapFile{Data: append([]byte("<!-- later -->"), source[name].Data...)}
	}
	a, err := Load(source)
	if err != nil {
		t.Fatal(err)
	}
	if !a.HasCompanySlots() {
		t.Fatal("the unfinished address went unnoticed")
	}
	disclosed, err := a.WithCompanyDisclosure("Example Street 1\n1234 Example")
	if err != nil {
		t.Fatal(err)
	}
	disclosed.now = func() time.Time { return time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC) }
	if _, body := siteAnswer(disclosed.Handler(nil), "https://devantler.tech/company/"); !strings.Contains(body, "later") || !strings.Contains(body, "Example Street 1") {
		t.Fatalf("the scheduled company page is %q", body)
	}
	if disclosed.HasCompanySlots() {
		t.Fatal("a scheduled page kept its placeholder")
	}
	broken := companyFixture()
	broken[firstMoment+"company/index.html"] = &fstest.MapFile{Data: []byte("no address")}
	if a, err = Load(broken); err != nil {
		t.Fatal(err)
	}
	if _, err = a.WithCompanyDisclosure("Example Street 1\n1234 Example"); err == nil {
		t.Fatal("a scheduled company page without its address was accepted")
	}
}

func TestScheduledVersionsNeverChangeTheTerms(t *testing.T) {
	same := orderTermsFixture()
	same[firstMoment+"blog/first/index.html"] = &fstest.MapFile{Data: []byte("<h1>First post</h1>")}
	if _, err := disclosedOrderTerms(t, same); err != nil {
		t.Fatalf("unchanged terms were refused: %v", err)
	}
	changed := orderTermsFixture()
	changed[firstMoment+"terms/index.html"] = &fstest.MapFile{Data: []byte(strings.Replace(string(changed["terms/index.html"].Data), "</main>", "<p>Another rule.</p></main>", 1))}
	if _, err := disclosedOrderTerms(t, changed); err == nil {
		t.Fatal("terms that change by the clock were accepted")
	}
}

func TestScheduledVersionsShowTheRelease(t *testing.T) {
	source := publicFixture()
	marker := &fstest.MapFile{Data: []byte("<h1>Site</h1>" + releaseMarker)}
	source["index.html"], source["da/index.html"] = marker, marker
	source[firstMoment+"index.html"] = &fstest.MapFile{Data: []byte("<h1>Site without the marker</h1>")}
	a, err := Load(source)
	if err != nil {
		t.Fatal(err)
	}
	version, err := ParseReleaseVersion("1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.WithReleaseVersion(version); err == nil {
		t.Fatal("a scheduled home page without the release link was accepted")
	}
}

func TestPackageCheckRefusesTermsThatChangeByTheClock(t *testing.T) {
	const phone = `<a data-company-phone href="tel:+4512345678">+45 12 34 56 78</a></body>`
	for _, tc := range []struct {
		name, page, old, changed string
	}{
		{"terms", "terms/index.html", "Keep this complete agreement.", "Another agreement."},
		{"Danish terms", "da/terms/index.html", "Gem hele denne aftale.", "En anden aftale."},
		{"missing terms", "terms/index.html", `data-legal-page="terms"`, ""},
		{"offer", "terms/index.html", `data-legal-page="terms"`, `data-legal-page="terms" data-offer-profile="pace"`},
		{"address", "company/index.html", "<address data-company-address data-pagefind-ignore>", "<address data-company-address data-pagefind-ignore><span>Extra</span>"},
		{"phone", "company/index.html", "</body>", phone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := orderTermsFixture()
			// The scheduled page differs as real builds do: other file names, the same text.
			ordinary := string(source[tc.page].Data)
			source[firstMoment+tc.page] = &fstest.MapFile{Data: []byte("<!-- another build -->" + ordinary)}
			a, err := Load(source)
			if err != nil {
				t.Fatal(err)
			}
			if err = a.CheckScheduledTerms(); err != nil {
				t.Fatalf("the same text was refused: %v", err)
			}
			if !strings.Contains(ordinary, tc.old) {
				t.Fatalf("the fixture lacks %q", tc.old)
			}
			source[firstMoment+tc.page] = &fstest.MapFile{Data: []byte(strings.Replace(ordinary, tc.old, tc.changed, 1))}
			if a, err = Load(source); err != nil {
				t.Fatal(err)
			}
			if a.CheckScheduledTerms() == nil {
				t.Fatal("a changed text was accepted")
			}
		})
	}
	// A site without terms takes no orders, so there is nothing to compare.
	a, err := Load(scheduledFixture())
	if err != nil {
		t.Fatal(err)
	}
	if err = a.CheckScheduledTerms(); err != nil {
		t.Fatal(err)
	}
}

func TestPackageCheckComparesTheProcessingAgreement(t *testing.T) {
	source := orderTermsFixture()
	agreement := func(text string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte(`<main data-processing-agreement="2026-12-01"><h1>Agreement</h1><p>` + text + `</p></main>`)}
	}
	source["processing-agreement/index.html"], source["da/processing-agreement/index.html"] = agreement("Same."), agreement("Samme.")
	source[firstMoment+"processing-agreement/index.html"] = agreement("Same.")
	a, err := Load(source)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.CheckScheduledTerms(); err != nil {
		t.Fatal(err)
	}
	source[firstMoment+"processing-agreement/index.html"] = agreement("Different.")
	if a, err = Load(source); err != nil {
		t.Fatal(err)
	}
	if a.CheckScheduledTerms() == nil {
		t.Fatal("a changed processing agreement was accepted")
	}
}

// Versions next to each other repeat nearly every file, so only distinct content may count
// towards the limit. Otherwise every scheduled date brings the site closer to it.
func TestRepeatedFilesCountOnce(t *testing.T) {
	large := bytes.Repeat([]byte("a"), maxArtifactBytes/5*2)
	files := scheduledFixture()
	for _, folder := range []string{"", firstMoment, secondMoment} {
		files[folder+"assets/film.webm"] = &fstest.MapFile{Data: large}
	}
	artifact, err := Load(files)
	if err != nil {
		t.Fatalf("the same file in three versions was refused: %v", err)
	}
	kept := &artifact.files["assets/film.webm"][0]
	for _, version := range artifact.scheduled {
		if &version.files["assets/film.webm"][0] != kept {
			t.Error("a repeated file is kept twice in memory")
		}
	}
	for i, folder := range []string{firstMoment, secondMoment} {
		other := bytes.Clone(large)
		other[0] = byte('b' + i)
		files[folder+"assets/film.webm"] = &fstest.MapFile{Data: other}
	}
	if _, err := Load(files); err == nil {
		t.Fatal("more distinct content than the limit was accepted")
	}
}
