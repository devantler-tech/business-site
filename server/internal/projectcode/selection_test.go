package projectcode

// cspell:words zipball npmjs

import (
	"maps"
	"slices"
	"testing"
)

// The recorded revisions decide what is packed. Reading a branch or a pull request again would
// be an unexpected request, which fails the test.
func TestExportSelectionIgnoresMovedAndDeletedBranches(t *testing.T) {
	client, rows := workClient(t)
	selection, err := client.SelectWork(t.Context(), fixtureRepository, []string{paidRequest}, []int{42})
	want := []Work{{Revision: changeHead, Review: true}, {Revision: branchHead, Purpose: "fix"}}
	if err != nil || selection.Revision != fixtureRevision || !selection.Omitted || !slices.Equal(selection.Work, want) {
		t.Fatalf("wrong selection: %+v, %v", selection, err)
	}
	maps.DeleteFunc(rows, func(path string, _ []byte) bool {
		return path != "zipball/"+changeHead && path != "zipball/"+branchHead
	})
	// The default branch still answers with fixtureRevision. The recorded one is another.
	selection.Revision = mergeHead
	rows["zipball/"+mergeHead] = fixtureArchive(t, fixtureFile{"base/main", "as it was at the stop"})
	archive, revisions, omitted, err := client.ExportSelection(t.Context(), fixtureRepository, selection)
	if err != nil || !omitted || !slices.Equal(revisions, []string{changeHead, branchHead}) {
		t.Fatal("wrong receipt for the recorded work", err)
	}
	files := exportedFiles(t, archive)
	if len(files) != 7 || files[1] != (fixtureFile{"default/main", "as it was at the stop"}) || files[3].body != "under review" {
		t.Fatal("the download followed the default branch instead of the recorded revision")
	}

	selection.Omitted = false
	rows["zipball/"+branchHead] = nil
	_, revisions, omitted, err = client.ExportSelection(t.Context(), fixtureRepository, selection)
	if err != nil || !omitted || !slices.Equal(revisions, []string{changeHead}) {
		t.Fatal("a revision that is gone was not reported as left out", err)
	}
}

func TestSelectWorkNeedsFinishedCodeThatCanBePacked(t *testing.T) {
	client := provider(t, fixtureArchive(t, fixtureFile{"root/.npmrc", "//registry.npmjs.org/:_password=fictional"}))
	client.http.Transport = workReplies{t, client.http.Transport, map[string][]byte{
		branchPage: []byte(`[{"name":"main","commit":{"sha":"` + fixtureRevision + `"}}]`),
	}}
	if selection, err := client.SelectWork(t.Context(), fixtureRepository, nil, nil); err == nil {
		t.Fatalf("recorded code that can't be collected: %+v", selection)
	}
}

func TestExportSelectionRefusesAnythingButRevisions(t *testing.T) {
	client := provider(t, fixtureArchive(t, fixtureFile{"root/main", "delivered"}))
	for name, selection := range map[string]Selection{
		"no revision":     {},
		"a branch":        {Revision: "main"},
		"work by name":    {Revision: fixtureRevision, Work: []Work{{Revision: "main"}}},
		"unknown purpose": {Revision: fixtureRevision, Work: []Work{{Revision: changeHead, Purpose: "other"}}},
	} {
		if _, _, _, err := client.ExportSelection(t.Context(), fixtureRepository, selection); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}
