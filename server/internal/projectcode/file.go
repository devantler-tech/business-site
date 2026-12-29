package projectcode

import (
	"context"
	"errors"
	"io/fs"
	"net/url"
)

// ErrNoFile means that the repository can be read and doesn't have the file.
var ErrNoFile = errors.New("the repository has no such file")

// maxFile bounds the memory that one file uses. The reader of a file sets its own limit.
const maxFile = 1 << 20

// File returns one file from the repository's default branch and the revision it was
// read at. ErrNoFile and ErrUnavailable are different answers: only the first one says
// something about the repository.
func (c *Client) File(ctx context.Context, repository, path string) ([]byte, string, error) {
	if !repositoryName.MatchString(repository) || !fs.ValidPath(path) || path == "." {
		return nil, "", ErrUnavailable
	}
	// This also proves that the token reaches the repository. GitHub gives the same
	// answer for a file that is missing and for a repository that is out of reach.
	token, revision, err := c.begin(ctx, repository)
	if err != nil {
		return nil, "", ErrUnavailable
	}
	address := url.URL{Path: "/repos/" + repository + "/contents/" + path, RawQuery: "ref=" + revision}
	content, err := c.get(ctx, token, address.String(), "application/vnd.github.raw+json", maxFile)
	if errors.Is(err, errNotFound) {
		return nil, revision, ErrNoFile
	}
	if err != nil {
		return nil, "", ErrUnavailable
	}
	return content, revision, nil
}

// Repositories names the repositories that the client's policy lets it read.
func (c *Client) Repositories(ctx context.Context) ([]string, error) {
	token, err := c.token(ctx)
	if err != nil || !credential(token) {
		return nil, ErrUnavailable
	}
	reached, err := c.reached(ctx, token)
	if err != nil {
		return nil, ErrUnavailable
	}
	names := make([]string, 0, len(reached))
	for _, repository := range reached {
		names = append(names, repository.Name)
	}
	return names, nil
}
