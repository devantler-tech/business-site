// Package projectcode packs a customer's project as a zip.
package projectcode

// cspell:words zipball

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ErrUnavailable omits the provider's response, the credential and the project.
var ErrUnavailable = errors.New("project code is unavailable")

// errNotFound stays in this package. It alone can't tell a missing file from a repository
// that is out of reach.
var errNotFound = errors.New("not found")

const (
	// maxArchive bounds the memory that one export uses for the archive and its copy.
	maxArchive = 64 << 20
	// archiveHost serves the archives that GitHub's API redirects to.
	archiveHost = "codeload.github.com"
)

var (
	repositoryName = regexp.MustCompile(`^devantler-tech/[a-z0-9][a-z0-9._-]{0,99}$`)
	revisionName   = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// ours are the parts of a project's repository that only work on Devantler Tech's
// platform and in its automation. They are not the customer's product.
var ours = []string{".claude", ".github", "deploy"}

// Client reads project repositories with a credential that can only read them.
type Client struct {
	base, archives string
	token          func(context.Context) (string, error)
	http           *http.Client
	turn           chan struct{} // one export at a time
}

// New makes a client without reading the credential or contacting the provider.
func New(base string, token func(context.Context) (string, error), client *http.Client) (*Client, error) {
	origin, err := safeOrigin(base)
	if err != nil || token == nil {
		return nil, ErrUnavailable
	}
	if client == nil {
		client = http.DefaultClient
	}
	c := &Client{base: origin, archives: archiveHost, token: token, turn: make(chan struct{}, 1)}
	bounded := *client
	bounded.Timeout = time.Minute
	// The archive's address carries its own short-lived authority, and Go leaves the
	// credential out when the host changes. No other destination is followed.
	bounded.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) > 1 || next.URL.Scheme != "https" || next.URL.Host != c.archives {
			return ErrUnavailable
		}
		return nil
	}
	c.http = &bounded
	return c, nil
}

// safeOrigin accepts the plain HTTPS address of a host.
func safeOrigin(base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", ErrUnavailable
	}
	return "https://" + u.Host, nil
}

// credential reports that a value can be sent as one bearer credential.
func credential(value string) bool {
	return value != "" && !strings.ContainsAny(value, " \t\r\n")
}

func (c *Client) takeTurn(ctx context.Context) bool {
	select {
	case c.turn <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (c *Client) releaseTurn() { <-c.turn }

// Export returns the code on the repository's default branch and its revision. The same
// revision always gives the same files.
func (c *Client) Export(ctx context.Context, repository string) ([]byte, string, error) {
	if !repositoryName.MatchString(repository) {
		return nil, "", ErrUnavailable
	}
	if !c.takeTurn(ctx) {
		return nil, "", ErrUnavailable
	}
	defer c.releaseTurn()
	token, revision, err := c.begin(ctx, repository)
	if err != nil {
		return nil, "", ErrUnavailable
	}
	archive, err := c.get(ctx, token, "/repos/"+repository+"/zipball/"+revision, "application/vnd.github+json", maxArchive)
	if err != nil {
		return nil, "", ErrUnavailable
	}
	_, name, _ := strings.Cut(repository, "/")
	packed, err := repack(archive, name)
	if err != nil {
		return nil, "", ErrUnavailable
	}
	return packed, revision, nil
}

// begin gives one token for the whole read, and the revision that the default branch is at.
func (c *Client) begin(ctx context.Context, repository string) (token, revision string, err error) {
	token, err = c.token(ctx)
	if err != nil || !credential(token) {
		return "", "", ErrUnavailable
	}
	head, err := c.get(ctx, token, "/repos/"+repository+"/commits/HEAD", "application/vnd.github.sha", 64)
	if err != nil || !revisionName.Match(head) {
		return "", "", ErrUnavailable
	}
	return token, string(head), nil
}

func (c *Client) get(ctx context.Context, token, path, accept string, limit int64) ([]byte, error) {
	body, _, err := c.getCounted(ctx, token, path, accept, limit)
	return body, err
}

// getCounted accounts for bytes read before an oversized or broken body was refused.
func (c *Client) getCounted(ctx context.Context, token, path, accept string, limit int64) ([]byte, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, 0, ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, 0, ErrUnavailable
	}
	defer func() { _ = res.Body.Close() }() // The bounded body is already read or refused.
	if res.StatusCode == http.StatusNotFound {
		return nil, 0, errNotFound
	}
	if res.StatusCode != http.StatusOK {
		return nil, 0, ErrUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	read := int64(len(body))
	if err != nil || read > limit {
		return nil, read, ErrUnavailable
	}
	return body, read, nil
}

type entry struct {
	name string
	file *zip.File
}

// Both downloads use the same path checks, platform exclusions and file order.
func productFiles(archive []byte) ([]entry, error) {
	source, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, ErrUnavailable
	}
	var entries []entry
	for _, file := range source.File {
		_, name, inside := strings.Cut(file.Name, "/")
		if !inside {
			return nil, ErrUnavailable
		}
		if name == "" || strings.HasSuffix(name, "/") {
			continue // A folder follows from its files.
		}
		if !fs.ValidPath(name) || strings.Contains(name, `\`) {
			return nil, ErrUnavailable
		}
		if top, _, _ := strings.Cut(name, "/"); slices.Contains(ours, top) {
			continue
		}
		entries = append(entries, entry{name, file})
	}
	if len(entries) == 0 {
		return nil, ErrUnavailable
	}
	slices.SortFunc(entries, func(a, b entry) int { return cmp.Compare(a.name, b.name) })
	return entries, nil
}

// repack copies the files into one folder named after the project, in a fixed order and
// without the parts that are ours. The files stay compressed, so an archive never
// unpacks to more memory than it has.
func repack(archive []byte, folder string) ([]byte, error) {
	entries, err := productFiles(archive)
	if err != nil {
		return nil, ErrUnavailable
	}
	var packed bytes.Buffer
	target := zip.NewWriter(&packed)
	for _, e := range entries {
		header := e.file.FileHeader
		header.Name = folder + "/" + e.name
		content, err := e.file.OpenRaw()
		if err != nil {
			return nil, ErrUnavailable
		}
		file, err := target.CreateRaw(&header)
		if err != nil {
			return nil, ErrUnavailable
		}
		if _, err := io.Copy(file, content); err != nil {
			return nil, ErrUnavailable
		}
	}
	if target.Close() != nil {
		return nil, ErrUnavailable
	}
	return packed.Bytes(), nil
}
