package projectcode

// cspell:words chainguard pousr

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// CheckError names the step that failed, and nothing about a project, a file or a token.
type CheckError string

func (e CheckError) Error() string { return string(e) }

const (
	// StepLogin means that the broker gave no token for the portal's identity.
	StepLogin CheckError = "login"
	// StepList means that the reviewed list of projects can't be read.
	StepList CheckError = "list"
	// StepAccess means that the token reaches another set of repositories than the reviewed list.
	StepAccess CheckError = "access"
	// StepCode means that a listed project's archive can't be downloaded or read.
	StepCode CheckError = "code"
	// StepCredentials means an archive contains text that looks like a credential.
	StepCredentials CheckError = "credentials"

	policyFolder = "/repos/devantler-tech/.github/contents/.github/chainguard/"
	// maxAnswer bounds the reviewed list and the list of what the token reaches.
	maxAnswer = 2 << 20
)

// reviewedList is the policy's whole block of repository numbers. Anything else in the
// block ends it, and the shorter list then differs from what the token reaches.
var reviewedList = regexp.MustCompile(`(?m)^repository_ids:\n((?: *- [0-9]+\n)+)`)

// Check checks the code archive of every project on the reviewed list named policy and
// throws it away. It also proves that the token reaches these projects and no others.
func (c *Client) Check(ctx context.Context, policy string) error {
	token, err := c.token(ctx)
	if err != nil || !credential(token) {
		return StepLogin
	}
	source, err := c.get(ctx, token, policyFolder+policy+".sts.yaml", "application/vnd.github.raw+json", maxAnswer)
	if err != nil {
		return StepList
	}
	reviewed := listedRepositories(source)
	if len(reviewed) == 0 {
		return StepList
	}
	reached, err := c.reached(ctx, token)
	if err != nil {
		return StepAccess
	}
	var numbers []int64
	for _, repository := range reached {
		numbers = append(numbers, repository.ID)
	}
	slices.Sort(numbers)
	if !slices.Equal(numbers, reviewed) {
		return StepAccess
	}
	for _, repository := range reached {
		if err := c.checkDefaultSnapshot(ctx, repository.Name); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) checkDefaultSnapshot(ctx context.Context, repository string) error {
	if !repositoryName.MatchString(repository) || !c.takeTurn(ctx) {
		return StepCode
	}
	defer c.releaseTurn()
	token, revision, err := c.begin(ctx, repository)
	if err != nil {
		return StepCode
	}
	source := workSource{c, token, "/repos/" + repository + "/", revision, maxArchive}
	_, _, _, err = source.pack(ctx, nil, false)
	return err
}

type reachedRepository struct {
	ID   int64  `json:"id"`
	Name string `json:"full_name"`
}

// reached gives every repository that the token can read. More than one answer holds are refused.
func (c *Client) reached(ctx context.Context, token string) ([]reachedRepository, error) {
	answer, err := c.get(ctx, token, "/installation/repositories?per_page=100", "application/vnd.github+json", maxAnswer)
	if err != nil {
		return nil, ErrUnavailable
	}
	var reached struct {
		Total        int                 `json:"total_count"`
		Repositories []reachedRepository `json:"repositories"`
	}
	if json.Unmarshal(answer, &reached) != nil || reached.Total != len(reached.Repositories) {
		return nil, ErrUnavailable
	}
	return reached.Repositories, nil
}

func listedRepositories(policy []byte) []int64 {
	block := reviewedList.FindSubmatch(policy)
	if block == nil {
		return nil
	}
	var numbers []int64
	for line := range strings.Lines(string(block[1])) {
		number, err := strconv.ParseInt(strings.Trim(line, " -\n"), 10, 64)
		if err != nil {
			return nil
		}
		numbers = append(numbers, number)
	}
	slices.Sort(numbers)
	return numbers
}

// Match known credential formats without retaining matches or extracting the archive.
var archiveCredential = regexp.MustCompile(
	`-----BEGIN ([A-Z0-9]+ )*PRIVATE KEY( BLOCK)?-----` +
		`|\b(gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{70,})\b` +
		`|\b(ghs_[0-9]+_[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)\b` +
		`|\b(sk|rk)_(live|test)_[A-Za-z0-9]{24,}\b` +
		`|(?i)\b((postgres(ql)?|mysql|mongodb(\+srv)?)://[^\s:/@'"]+` +
		`|redis(s)?://[^\s:/@'"]*):[^\s/@'"]+@[a-z0-9\[]`,
)

func checkArchive(ctx context.Context, archive []byte) error {
	source, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil || len(source.File) == 0 {
		return StepCode
	}
	for _, file := range source.File {
		content, err := file.Open()
		if err != nil {
			return StepCode
		}
		input := archiveScanInput{ctx: ctx, body: content}
		found := archiveCredential.MatchReader(bufio.NewReader(&input))
		if content.Close() != nil {
			return StepCode
		}
		if found {
			return StepCredentials
		}
		if input.end != io.EOF {
			return StepCode
		}
	}
	return nil
}

// A negative match alone does not distinguish end of a member from a read failure.
// Read each member to its checksum and remember how the scan ended.
type archiveScanInput struct {
	ctx  context.Context
	body io.Reader
	end  error
}

func (input *archiveScanInput) Read(buffer []byte) (int, error) {
	if input.end == nil {
		input.end = input.ctx.Err()
	}
	if input.end != nil {
		return 0, input.end
	}
	n, err := input.body.Read(buffer)
	input.end = err
	return n, err
}
