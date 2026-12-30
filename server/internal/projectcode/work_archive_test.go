package projectcode

// cspell:words npmjs userconfig zipball

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestHandoverCopiesLoginFreeNPMConfig(t *testing.T) {
	const settings = "# Public packages only\r\n" +
		"registry = https://registry.npmjs.org/\r\n" +
		"; Scoped packages use the same registry\r\n" +
		"@example:registry='https://registry.npmjs.org/'\r\n" +
		"install-links=true\r\n"
	client := provider(t, fixtureArchive(t, fixtureFile{"root/app/.npmrc", settings}))
	source := workSource{client, fixtureToken, "/repos/" + fixtureRepository + "/", fixtureRevision, maxArchive}
	archive, revisions, omitted, err := source.pack(t.Context(), nil, false)
	if err != nil || len(revisions) != 0 || omitted {
		t.Fatal("a login-free .npmrc was refused")
	}
	files := exportedFiles(t, archive)
	if len(files) != 2 || files[1] != (fixtureFile{"default/app/.npmrc", settings}) {
		t.Fatal("the public npm settings changed or were omitted")
	}
}

func TestHandoverRefusesUnsafeNPMConfigInFinishedCode(t *testing.T) {
	for name, settings := range map[string]string{
		"scoped token":           "//registry.npmjs.org/:_authToken=fictional",
		"environment token":      "//registry.npmjs.org/:_authToken=$" + "{NPM_TOKEN}",
		"username":               "//registry.npmjs.org/:username=fictional",
		"password":               "//registry.npmjs.org/:_password=fictional",
		"escaped auth setting":   "\"_auth\"=fictional",
		"commented credential":   "; //registry.npmjs.org/:_authToken=fictional",
		"recognized credential":  "# ghp_" + strings.Repeat("x", 36),
		"user info":              "registry=https://" + url.UserPassword("user", "fixture").String() + "@registry.npmjs.org/",
		"encoded user info":      "registry=https://user%3Afixture%40registry.npmjs.org/",
		"registry query":         "registry=https://registry.npmjs.org/?token=fictional",
		"registry fragment":      "registry=https://registry.npmjs.org/#token",
		"registry path":          "registry=https://registry.example.invalid/fixture-token/account/",
		"substituted registry":   "registry=$" + "{NPM_REGISTRY}",
		"invalid assignment":     "registry",
		"duplicate assignment":   "registry=https://registry.npmjs.org/\nregistry=https://registry.npmjs.org/",
		"continuation ambiguity": "registry=https://registry.npmjs.org/\\\ninstall-links=true",
		"credential file option": "userconfig=/home/example/config",
		"unknown setting":        "other=fixture",
	} {
		t.Run(name, func(t *testing.T) {
			client := provider(t, fixtureArchive(t, fixtureFile{"root/.NPMRC", settings}))
			source := workSource{client, fixtureToken, "/repos/" + fixtureRepository + "/", fixtureRevision, maxArchive}
			data, revisions, omitted, err := source.pack(t.Context(), nil, false)
			if err != StepCredentials || data != nil || revisions != nil || omitted {
				t.Fatal("unsafe npm settings were not refused without a receipt")
			}
		})
	}
}

func TestHandoverContinuesAfterRejectingFirstSnapshot(t *testing.T) {
	oversized := fixtureArchive(t, fixtureFile{"work/file", "source"})
	directory := bytes.Index(oversized, []byte("PK\x01\x02"))
	if directory < 0 {
		t.Fatal("fixture has no central directory")
	}
	binary.LittleEndian.PutUint32(oversized[directory+24:], maxArchive+1)
	for name, rejected := range map[string][]byte{
		"oversized": oversized,
		"unsafe": fixtureArchive(t,
			fixtureFile{"work/app", "this file is safe on its own"},
			fixtureFile{"work/config/.npmrc", "//registry.npmjs.org/:_authToken=fictional"},
		),
	} {
		t.Run(name, func(t *testing.T) {
			client, rows := workClient(t)
			rows["zipball/"+changeHead] = rejected
			body, revision, work, omitted, err := client.ExportWithWork(t.Context(), fixtureRepository, []string{paidRequest}, []int{42})
			if err != nil || revision != fixtureRevision || !omitted || !slices.Equal(work, []string{branchHead}) {
				t.Fatal("a rejected snapshot affected the retained revisions")
			}
			files := exportedFiles(t, body)
			if len(files) != 4 || files[1] != (fixtureFile{"default/main", "delivered"}) ||
				files[3] != (fixtureFile{"unfinished/001/files/app", "draft"}) || !strings.Contains(files[0].body, "left out") {
				t.Fatal("the download did not keep only the finished and accepted unfinished code")
			}
		})
	}
}

func TestHandoverCompressedBudgetIncludesHeadersAndDirectory(t *testing.T) {
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	var total archiveSize
	for _, folder := range []string{"", "unfinished/001/"} {
		part, err := stagePart(t.Context(), maxArchive, func(d *download) error {
			return d.note(folder, "A note.\n")
		})
		if err != nil {
			t.Fatal(err)
		}
		total = total.add(part.size)
		for _, file := range part.files {
			if err := writer.Copy(file); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if size := total.compressed + zipEndSize(total.members); size != data.Len() {
		t.Fatalf("charged %d bytes for a %d-byte ZIP", size, data.Len())
	}

	limit := archiveSize{maxArchive, maxArchive - zipEndSize(1), 1}
	if !limit.fits() || limit.add(archiveSize{plain: 1}).fits() || limit.add(archiveSize{compressed: 1}).fits() ||
		limit.add(archiveSize{members: 1<<16 - 2}).fits() {
		t.Fatal("the combined budget failed to enforce its ZIP size or plain limits")
	}
}

func TestHandoverOmissionNoteFitsTheSameBudget(t *testing.T) {
	noteSize := func(text string) archiveSize {
		t.Helper()
		part, err := stagePart(t.Context(), maxArchive, func(d *download) error {
			return d.note("", text)
		})
		if err != nil {
			t.Fatal(err)
		}
		return part.size
	}
	without, with := noteSize(handoverIntro), noteSize(handoverOmissions)
	if with.plain > without.plain || with.compressed > without.compressed || with.members != without.members {
		t.Fatal("an omission can make a previously fitting download exceed its budget")
	}
}
