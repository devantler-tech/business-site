package identity

import (
	"context"
	"errors"

	"github.com/devantler-tech/business-site/server/internal/projectcode"
)

// applicationFilePath is where a repository says which applications it holds.
const applicationFilePath = ".github/devantler-tech.yaml"

// ApplicationFiles reads the repositories that the portal has been given access to.
type ApplicationFiles interface {
	Repositories(ctx context.Context) ([]string, error)
	File(ctx context.Context, repository, path string) (content []byte, revision string, err error)
}

// LinkApplicationFiles supplies the files that the portal registers our own applications from.
func (s *Foundation) LinkApplicationFiles(files ApplicationFiles) error {
	if s == nil || files == nil {
		return ErrDenied
	}
	s.applicationFiles = files
	return nil
}

// applicationMistake is why a repository's applications can't be registered. It never
// repeats what the file says.
type applicationMistake struct {
	Repository string // empty when the mistake is about no single repository of ours
	Problem    string
}

func (m applicationMistake) String() string {
	if m.Repository == "" {
		return m.Problem
	}
	return m.Repository + ": " + m.Problem
}

// readApplicationFiles gives the applications that the repositories list, and what is wrong
// with the rest. A repository that has a mistake or gives no answer adds nothing and holds
// no other one back.
func readApplicationFiles(ctx context.Context, files ApplicationFiles) ([]internalApplication, []applicationMistake) {
	return readSuggestionFiles(ctx, files, false)
}

// readSuggestionFiles admits the optional suggestions field only when enabled.
func readSuggestionFiles(ctx context.Context, files ApplicationFiles, enabled bool) ([]internalApplication, []applicationMistake) {
	repositories, err := files.Repositories(ctx)
	if err != nil {
		return nil, []applicationMistake{{Problem: "the list of repositories can't be read"}}
	}
	var listed []internalApplication
	var mistakes []applicationMistake
	holders := map[string]int{}
	for _, repository := range repositories {
		if !projectRepositoryName.MatchString(repository) {
			mistakes = append(mistakes, applicationMistake{Problem: "a repository isn't one of ours"})
			continue
		}
		raw, _, err := files.File(ctx, repository, applicationFilePath)
		if errors.Is(err, projectcode.ErrNoFile) {
			continue
		}
		if err != nil {
			mistakes = append(mistakes, applicationMistake{repository, "the file can't be read"})
			continue
		}
		applications, err := parseApplicationList(repository, raw, enabled)
		if err != nil {
			mistakes = append(mistakes, applicationMistake{repository, err.Error()})
			continue
		}
		for _, application := range applications {
			holders[application.Key]++
		}
		listed = append(listed, applications...)
	}
	// The key is the application's identity in the portal, so nobody can say which one it means.
	var applications []internalApplication
	for _, application := range listed {
		if holders[application.Key] > 1 {
			mistakes = append(mistakes, applicationMistake{application.Repository, "another repository has an application with the same key"})
			continue
		}
		applications = append(applications, application)
	}
	return applications, mistakes
}
