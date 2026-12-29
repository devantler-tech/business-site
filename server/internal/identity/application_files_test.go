package identity

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/projectcode"
)

// fixtureFiles holds the application file of each repository. An empty one can't be read.
type fixtureFiles struct {
	names []string
	files map[string]string
	read  func() // called for every list of repositories
}

func (f fixtureFiles) Repositories(context.Context) ([]string, error) {
	if f.read != nil {
		f.read()
	}
	if f.names == nil {
		return nil, projectcode.ErrUnavailable
	}
	return f.names, nil
}

func (f fixtureFiles) File(_ context.Context, repository, path string) ([]byte, string, error) {
	content, there := f.files[repository]
	switch {
	case path != applicationFilePath || there && content == "":
		return nil, "", projectcode.ErrUnavailable
	case !there:
		return nil, "", projectcode.ErrNoFile
	}
	return []byte(content), "", nil
}

func TestApplicationFilesAreReadFromEveryRepository(t *testing.T) {
	guide := strings.ReplaceAll(khoistApplicationFile, "khoist-documentation", "guide")
	files := fixtureFiles{
		names: []string{"devantler-tech/without", "devantler-tech/broken", "devantler-tech/silent", "someone-else/project", "devantler-tech/khoist", "devantler-tech/guide"},
		files: map[string]string{
			"devantler-tech/broken": "applications: secret\n",
			"devantler-tech/silent": "",
			"someone-else/project":  khoistApplicationFile,
			"devantler-tech/khoist": khoistApplicationFile,
			"devantler-tech/guide":  guide,
		},
	}
	keys := func(applications []internalApplication) (keys []string) {
		for _, application := range applications {
			keys = append(keys, application.Repository+" "+application.Key)
		}
		return keys
	}
	got, mistakes := readApplicationFiles(t.Context(), files)
	if !slices.Equal(keys(got), []string{"devantler-tech/khoist khoist-documentation", "devantler-tech/guide guide"}) {
		t.Errorf("read %v", keys(got))
	}
	want := []applicationMistake{
		{"devantler-tech/broken", "the file must hold one list named applications, and nothing else"},
		{"devantler-tech/silent", "the file can't be read"},
		{"", "a repository isn't one of ours"},
	}
	if !slices.Equal(mistakes, want) {
		t.Errorf("the mistakes are %v", mistakes)
	}

	// Two repositories with the same key register nothing for it, and the rest goes on.
	files.names = []string{"devantler-tech/khoist", "devantler-tech/copy", "devantler-tech/guide"}
	files.files["devantler-tech/copy"] = khoistApplicationFile
	got, mistakes = readApplicationFiles(t.Context(), files)
	if !slices.Equal(keys(got), []string{"devantler-tech/guide guide"}) || !slices.Equal(mistakes, []applicationMistake{
		{"devantler-tech/khoist", "another repository has an application with the same key"},
		{"devantler-tech/copy", "another repository has an application with the same key"},
	}) {
		t.Errorf("read %v with %v", keys(got), mistakes)
	}

	if got, mistakes = readApplicationFiles(t.Context(), fixtureFiles{}); got != nil || mistakes == nil {
		t.Errorf("without a list of repositories the portal read %v", got)
	}
	if err := new(Foundation).LinkApplicationFiles(nil); !errors.Is(err, ErrDenied) {
		t.Errorf("no files were linked: %v", err)
	}
}
