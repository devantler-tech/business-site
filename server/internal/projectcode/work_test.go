package projectcode

// cspell:words udeladt zipball

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const (
	paidRequest  = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	otherRequest = "AAAAAAAAAAAAAAAAAAAAAAAAAA"
	changeHead   = "1111111111111111111111111111111111111111"
	branchHead   = "2222222222222222222222222222222222222222"
	mergeHead    = "3333333333333333333333333333333333333333"
	otherHead    = "4444444444444444444444444444444444444444"
	branchPage   = "branches?per_page=100&page=1"
	refPath      = "git/ref/pull/42/"
)

// workReplies supplies only repository content reads. There is no pull request API.
type workReplies struct {
	t *testing.T
	http.RoundTripper
	bodies map[string][]byte
}

func (f workReplies) RoundTrip(r *http.Request) (*http.Response, error) {
	const base = "/repos/" + fixtureRepository + "/"
	path := strings.TrimPrefix(r.URL.RequestURI(), base)
	if path == "commits/HEAD" || path == "zipball/"+fixtureRevision || path == "/archive?token=short-lived" {
		return f.RoundTripper.RoundTrip(r)
	}
	body, ok := f.bodies[path]
	if !ok || r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+fixtureToken {
		f.t.Error("unexpected request for project work")
		return nil, ErrUnavailable
	}
	status := http.StatusOK
	if body == nil {
		status = http.StatusNotFound
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
}

func workClient(t *testing.T) (*Client, map[string][]byte) {
	t.Helper()
	client := provider(t, fixtureArchive(t, fixtureFile{"base/main", "delivered"}, fixtureFile{"base/deploy/private", "ours"}))
	rows := map[string][]byte{
		branchPage: []byte(`[
  {"name":"work/` + paidRequest + `/fix","commit":{"sha":"` + branchHead + `"}},
  {"name":"work/` + otherRequest + `/feature","commit":{"sha":"` + otherHead + `"}},
  {"name":"private-draft","commit":{"sha":"` + changeHead + `"}},
  {"name":"main","commit":{"sha":"` + fixtureRevision + `"}}
  ]`),
		refPath + "head":           []byte(`{"ref":"refs/pull/42/head","object":{"type":"commit","sha":"` + changeHead + `"}}`),
		refPath + "merge":          []byte(`{"ref":"refs/pull/42/merge","object":{"type":"commit","sha":"` + mergeHead + `"}}`),
		"pulls/42":                 nil,
		"git/commits/" + mergeHead: []byte(`{"sha":"` + mergeHead + `","parents":[{"sha":"` + fixtureRevision + `"},{"sha":"` + changeHead + `"}],"message":"internal discussion"}`),
		"compare/" + fixtureRevision + "..." + branchHead + "?per_page=1": []byte(`{"status":"diverged","ahead_by":1,"base_commit":{"sha":"` + fixtureRevision + `"}}`),
		"compare/" + fixtureRevision + "..." + changeHead + "?per_page=1": []byte(`{"status":"ahead","ahead_by":1,"base_commit":{"sha":"` + fixtureRevision + `"}}`),
		"zipball/" + changeHead: fixtureArchive(t, fixtureFile{"pr/app", "under review"}, fixtureFile{"pr/.github/private", "ours"}, fixtureFile{"pr/app2/deploy/notes", "the customer's folder"}),
		"zipball/" + branchHead: fixtureArchive(t, fixtureFile{"work/app", "draft"}, fixtureFile{"work/.claude/private", "ours"}),
	}
	client.http.Transport = workReplies{t, client.http.Transport, rows}
	return client, rows
}

func TestExportWithWork(t *testing.T) {
	client, _ := workClient(t)
	export := func() []byte {
		body, head, revisions, omitted, err := client.ExportWithWork(t.Context(), fixtureRepository, []string{paidRequest}, []int{42})
		if err != nil || !omitted || head != fixtureRevision || !slices.Equal(revisions, []string{changeHead, branchHead}) {
			t.Fatal("wrong download receipt")
		}
		return body
	}
	body := export()
	if !bytes.Equal(body, export()) {
		t.Fatal("same revisions gave different downloads")
	}
	files := exportedFiles(t, body)
	names := []string{"README.txt", "default/main", "unfinished/001/README.txt", "unfinished/001/files/app", "unfinished/001/files/app2/deploy/notes", "unfinished/002/README.txt", "unfinished/002/files/app"}
	if len(files) != len(names) {
		t.Fatal("unexpected file count")
	}
	for i, file := range files {
		if file.name != names[i] {
			t.Fatal("wrong file or ordering")
		}
		for _, excluded := range []string{"private-draft", "internal discussion", paidRequest, otherRequest, "ours"} {
			if strings.Contains(file.body, excluded) {
				t.Fatal("internal metadata was copied")
			}
		}
	}
	if files[1].body != "delivered" || files[3].body != "under review" || files[4].body != "the customer's folder" || files[6].body != "draft" ||
		!strings.Contains(files[0].body, "left out") || !strings.Contains(files[0].body, "udeladt") ||
		!strings.Contains(files[2].body, "review") || !strings.Contains(files[5].body, "fix") {
		t.Fatal("wrong snapshot or missing explanation")
	}
}

func TestWorkNeedsIndependentEvidence(t *testing.T) {
	for name, adjust := range map[string]func(map[string][]byte){
		"no merge reference": func(rows map[string][]byte) { rows[refPath+"merge"] = nil },
		"merge from another revision": func(rows map[string][]byte) {
			key := "git/commits/" + mergeHead
			rows[key] = bytes.Replace(rows[key], []byte(fixtureRevision), []byte(otherHead), 1)
		},
		"no local branch": func(rows map[string][]byte) {
			rows[branchPage] = bytes.Replace(rows[branchPage], []byte(changeHead), []byte(fixtureRevision), 1)
		},
		"a different project's branch": func(rows map[string][]byte) {
			rows[branchPage] = bytes.Replace(rows[branchPage], []byte("private-draft"), []byte("work/"+otherRequest+"/fix"), 1)
		},
		"ambiguous aliases": func(rows map[string][]byte) {
			rows[branchPage] = bytes.Replace(rows[branchPage], []byte(otherHead), []byte(changeHead), 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			client, rows := workClient(t)
			delete(rows, "zipball/"+changeHead)
			adjust(rows)
			_, _, work, omitted, err := client.ExportWithWork(t.Context(), fixtureRepository, []string{paidRequest}, []int{42})
			if err != nil || !omitted || !slices.Equal(work, []string{branchHead}) {
				t.Fatal("an uncertain branch was not left out")
			}
		})
	}
}

func TestADeliveredChangeIsNotLeftOut(t *testing.T) {
	client, rows := workClient(t)
	// GitHub drops the merge reference when a pull closes. The branch can stay.
	delete(rows, "zipball/"+changeHead)
	rows[refPath+"merge"] = nil
	rows["compare/"+fixtureRevision+"..."+changeHead+"?per_page=1"] = []byte(`{"status":"behind","ahead_by":0,"base_commit":{"sha":"` + fixtureRevision + `"}}`)
	rows[branchPage] = []byte(`[
  {"name":"work/` + paidRequest + `/fix","commit":{"sha":"` + branchHead + `"}},
  {"name":"customer-fix","commit":{"sha":"` + changeHead + `"}},
  {"name":"main","commit":{"sha":"` + fixtureRevision + `"}}
  ]`)
	_, _, work, omitted, err := client.ExportWithWork(t.Context(), fixtureRepository, []string{paidRequest}, []int{42})
	if err != nil || omitted || !slices.Equal(work, []string{branchHead}) {
		t.Fatal("a change that is already in the default branch made the download incomplete")
	}
}

func TestSquashMergedWorkIsAlreadyDelivered(t *testing.T) {
	for _, trial := range []struct {
		name        string
		branchAlive bool
		inDefault   bool
	}{
		{"branch still exists", true, true},
		{"branch was removed", false, true},
		{"merge only reached another base", true, false},
	} {
		t.Run(trial.name, func(t *testing.T) {
			client, rows := workClient(t)
			rows[refPath+"merge"] = nil
			rows["pulls/42"] = []byte(`{"number":42,"state":"closed","merged":true,"merge_commit_sha":"` + mergeHead +
				`","base":{"repo":{"full_name":"` + fixtureRepository + `"}},"head":{"sha":"` + changeHead + `"}}`)
			state, ahead := "behind", "0"
			if !trial.inDefault {
				state, ahead = "ahead", "1"
			}
			rows["compare/"+fixtureRevision+"..."+mergeHead+"?per_page=1"] = []byte(`{"status":"` + state +
				`","ahead_by":` + ahead + `,"base_commit":{"sha":"` + fixtureRevision + `"}}`)
			branch := ""
			if trial.branchAlive {
				branch = `,{"name":"customer-fix","commit":{"sha":"` + changeHead + `"}}`
			} else {
				rows[refPath+"head"] = nil
			}
			rows[branchPage] = []byte(`[{"name":"main","commit":{"sha":"` + fixtureRevision + `"}}` + branch + `]`)
			_, head, work, omitted, err := client.ExportWithWork(t.Context(), fixtureRepository, []string{paidRequest}, []int{42})
			if err != nil || head != fixtureRevision || len(work) != 0 || omitted == trial.inDefault {
				t.Fatal("squash evidence did not match what the pinned default contains")
			}
		})
	}
}

func TestDependencyBranchesDoNotMakeHandoverIncomplete(t *testing.T) {
	client, rows := workClient(t)
	rows[branchPage] = []byte(`[
  {"name":"main","commit":{"sha":"` + fixtureRevision + `"}},
  {"name":"dependabot/go_modules/patch","commit":{"sha":"` + branchHead + `"}},
  {"name":"renovate/patch","commit":{"sha":"` + otherHead + `"}}
  ]`)
	_, head, work, omitted, err := client.ExportWithWork(t.Context(), fixtureRepository, []string{paidRequest}, nil)
	if err != nil || head != fixtureRevision || len(work) != 0 || omitted {
		t.Fatal("dependency branches made the handover incomplete")
	}
}

func TestRejectedSnapshotStillUsesItsReadBudget(t *testing.T) {
	client, _ := workClient(t)
	source := workSource{client, fixtureToken, "/repos/" + fixtureRepository + "/", fixtureRevision, 8}
	body, err := source.get(t.Context(), "zipball/"+branchHead, maxArchive)
	if !errors.Is(err, ErrUnavailable) || body != nil || source.remaining != -1 {
		t.Fatal("the oversized response was not counted against the shared read budget")
	}
}

func TestWorkBranchNeedsPaymentAndUnmergedChanges(t *testing.T) {
	client, rows := workClient(t)
	delete(rows, "zipball/"+branchHead)
	key := "compare/" + fixtureRevision + "..." + branchHead + "?per_page=1"
	delete(rows, key)
	for _, ids := range [][]string{nil, {paidRequest}} {
		if ids != nil {
			rows[key] = []byte(`{"status":"behind","ahead_by":0,"base_commit":{"sha":"` + fixtureRevision + `"}}`)
		}
		body, _, work, omitted, err := client.ExportWithWork(t.Context(), fixtureRepository, ids, nil)
		if err != nil || !omitted || len(work) != 0 || len(exportedFiles(t, body)) != 2 {
			t.Fatal("expected only the default branch and the note")
		}
	}
}

func TestWorkOnALaterPage(t *testing.T) {
	client, rows := workClient(t)
	var first []string
	for i := range 100 {
		first = append(first, fmt.Sprintf(`{"name":"branch-%d","commit":{"sha":"%s"}}`, i, fixtureRevision))
	}
	rows[branchPage] = []byte("[" + strings.Join(first, ",") + "]")
	rows["branches?per_page=100&page=2"] = []byte(`[{"name":"work/` + paidRequest + `/fix","commit":{"sha":"` + branchHead + `"}}]`)
	body, _, work, omitted, err := client.ExportWithWork(t.Context(), fixtureRepository, []string{paidRequest}, nil)
	if err != nil || omitted || !slices.Equal(work, []string{branchHead}) || strings.Contains(exportedFiles(t, body)[0].body, "left out") {
		t.Fatal("wrong download after reading the second page")
	}
}

func specialArchive(t *testing.T, mode fs.FileMode) []byte {
	t.Helper()
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	header := zip.FileHeader{Name: "work/file", Comment: "private comment"}
	header.SetMode(mode)
	w, err := writer.CreateHeader(&header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, "data"); err != nil || writer.Close() != nil {
		t.Fatal("cannot make test archive")
	}
	return data.Bytes()
}

func TestUnsafeWorkDoesNotRefuseTheDefaultDownload(t *testing.T) {
	sensitive := fixtureArchive(t, fixtureFile{"work/file", "-----BEGIN " + "PRIVATE KEY-----"})
	for name, body := range map[string][]byte{
		"credential":       sensitive,
		"private settings": fixtureArchive(t, fixtureFile{"work/config/.env.local", "data"}),
		"two roots":        fixtureArchive(t, fixtureFile{"work/app", "a"}, fixtureFile{"other/private", "b"}),
		"duplicate name":   fixtureArchive(t, fixtureFile{"work/a", "a"}, fixtureFile{"work/A", "b"}),
		"link":             specialArchive(t, fs.ModeSymlink|0o777),
		"unreadable":       []byte("bad archive"),
		"missing":          nil,
	} {
		t.Run(name, func(t *testing.T) {
			client, rows := workClient(t)
			rows["zipball/"+branchHead] = body
			data, head, work, omitted, err := client.ExportWithWork(t.Context(), fixtureRepository, []string{paidRequest}, nil)
			if err != nil || head != fixtureRevision || len(work) != 0 || !omitted {
				t.Fatal("the unfinished branch should be omitted and the default retained")
			}
			files := exportedFiles(t, data)
			if len(files) != 2 || !strings.Contains(files[0].body, "left out") || files[1].body != "delivered" {
				t.Fatal("the archive did not record the omission and retain delivered code")
			}
		})
	}
	_, rows := workClient(t)
	client := provider(t, sensitive)
	client.http.Transport = workReplies{t, client.http.Transport, rows}
	if data, _, _, _, err := client.ExportWithWork(t.Context(), fixtureRepository, []string{paidRequest}, nil); err == nil || data != nil {
		t.Fatal("a secret on the default branch reached the download")
	}
}

func TestWorkSharesBudgetsAndDropsMetadata(t *testing.T) {
	client, rows := workClient(t)
	rows["zipball/"+branchHead] = specialArchive(t, 0o755)
	data, _, _, _, err := client.ExportWithWork(t.Context(), fixtureRepository, []string{paidRequest}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	last := r.File[len(r.File)-1]
	if last.Comment != "" || last.Mode().Perm() != 0o755 {
		t.Fatal("unexpected file metadata")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if data, _, _, _, err := client.ExportWithWork(ctx, fixtureRepository, nil, nil); !errors.Is(err, ErrUnavailable) || data != nil {
		t.Fatal("a cancelled export returned a download")
	}
	d := download{plain: 7}
	d.writer = zip.NewWriter(&d)
	archive := fixtureArchive(t, fixtureFile{"work/.env.example", "text"})
	if d.files(t.Context(), "a/", archive) != nil || d.files(t.Context(), "b/", archive) == nil {
		t.Fatal("the second snapshot did not share the plain file limit")
	}
}

// A merged pull is already in the default branch. It must not leave the
// operator waiting for another handover, even after its branch is gone.
func TestWorkAlreadyDelivered(t *testing.T) {
	client, rows := workClient(t)
	rows[branchPage] = []byte(`[{"name":"main","commit":{"sha":"` + fixtureRevision + `"}}]`)
	rows[refPath+"merge"] = nil
	key := "compare/" + fixtureRevision + "..." + changeHead + "?per_page=1"
	for _, status := range []string{"behind", "ahead", "unknown"} {
		ahead := 0
		if status == "ahead" {
			ahead = 1
		}
		rows[key] = fmt.Appendf(nil, `{"status":"%s","ahead_by":%d,"base_commit":{"sha":"%s"}}`, status, ahead, fixtureRevision)
		body, _, work, omitted, err := client.ExportWithWork(t.Context(), fixtureRepository, []string{paidRequest}, []int{42})
		if err != nil || len(work) != 0 || omitted != (status != "behind") || len(exportedFiles(t, body)) != 2 {
			t.Fatalf("wrong collection result for a %s pull", status)
		}
	}
}
