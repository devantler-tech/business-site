// Command worker-mcp exposes the client-work API to one local MCP client.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/devantler-tech/business-site/server/internal/workermcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	if err := run(context.Background(), os.Args[1:], &mcp.StdioTransport{}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func workerOptions(flags *flag.FlagSet) *workermcp.Options {
	var options workermcp.Options
	flags.BoolVar(&options.AtRoot, "at-root", true, "portal has its own host (use -at-root=false on a shared host)")
	flags.BoolVar(&options.WorkProof, "work-proof", false, "let work_release pass on a signed delivery receipt")
	flags.BoolVar(&options.Suggestions, "suggestions", false, "accept Pace suggestions and pass signed previews with -work-proof")
	flags.BoolVar(&options.Questions, "questions", false, "enable work_ask to submit a customer question for review")
	flags.BoolVar(&options.ReviewQuestions, "review-questions", false, "enable only the independent question reviewer tools")
	return &options
}

func run(ctx context.Context, args []string, transport mcp.Transport) error {
	flags := flag.NewFlagSet("worker-mcp", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	origin := flags.String("origin", "", "HTTPS origin of the worker API")
	bearerFile := flags.String("bearer-file", "", "absolute path to the calling worker's proof file")
	options := workerOptions(flags)
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || options.Suggestions && !options.WorkProof ||
		options.ReviewQuestions && (options.Questions || options.WorkProof) {
		return errors.New("usage: worker-mcp -origin https://portal.example -bearer-file /path/to/proof [-at-root=false] [[-work-proof [-suggestions]] [-questions] | -review-questions]")
	}
	base, err := url.Parse(*origin)
	if err != nil || base.Scheme != "https" || base.Hostname() == "" || base.User != nil ||
		base.RawQuery != "" || base.ForceQuery || base.Fragment != "" || base.RawPath != "" ||
		(base.Path != "" && base.Path != "/") || !filepath.IsAbs(*bearerFile) {
		return errors.New("worker-mcp needs an HTTPS origin and an absolute bearer-file path")
	}
	network := http.DefaultTransport.(*http.Transport).Clone()
	network.Proxy = nil
	defer network.CloseIdleConnections()
	client := &http.Client{
		Transport: network,
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	server := workermcp.NewServerWithOptions(base, client, func() (string, error) { return readBearer(*bearerFile) }, *options)
	if err := server.Run(ctx, transport); err != nil {
		return errors.New("worker MCP connection failed")
	}
	return nil
}

// Read each call's short-lived proof from the same private mount. A client can
// rotate its own proof atomically without restarting the stdio process.
func readBearer(filename string) (string, error) {
	unavailable := errors.New("worker proof is unavailable")
	root, err := os.OpenRoot(filepath.Dir(filename))
	if err != nil {
		return "", unavailable
	}
	defer func() { _ = root.Close() }()

	file, err := root.OpenFile(filepath.Base(filename), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", unavailable
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return "", unavailable
	}
	const limit = 16 << 10
	proof, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(proof) > limit {
		return "", unavailable
	}
	value := strings.TrimSuffix(strings.TrimSuffix(string(proof), "\n"), "\r")
	if value == "" || strings.ContainsAny(value, " \t\r\n") {
		return "", unavailable
	}
	return value, nil
}
