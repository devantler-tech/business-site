package runtimeapp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/devantler-tech/business-site/server/internal/projectcode"
)

// ErrProjectCodeVerification reports a failed trial of the code download.
var ErrProjectCodeVerification = errors.New("project code download: failed")

const (
	projectCodeAPI = "https://api.github.com"
	// The policy with this name in devantler-tech/.github says what the portal may read.
	projectCodeBroker, projectCodePolicy = "https://sts.platform.devantler.tech", "portal-project-code"
)

// linkProjectCode does not read the identity at startup. Every export reads it again from
// its confined projection, so it can be renewed while the portal runs.
func linkProjectCode(f *identity.Foundation, identityFile string) error {
	if identityFile == "" {
		return nil
	}
	client, err := projectCodeClient(identityFile)
	if err != nil || f.LinkProjectCode(client) != nil {
		return ErrConfig
	}
	return nil
}

func projectCodeClient(identityFile string) (*projectcode.Client, error) {
	if os.Geteuid() <= 0 || os.Getegid() <= 0 {
		return nil, ErrConfig
	}
	token, err := projectcode.Broker(projectCodeBroker, projectCodePolicy, func() (string, error) {
		data, err := projectionBytes(identityFile)
		if err != nil {
			return "", ErrConfig
		}
		return trimInputLineEnding(string(data)), nil
	}, nil)
	if err != nil {
		return nil, ErrConfig
	}
	return projectcode.New(projectCodeAPI, token, nil)
}

// VerifyProjectCode downloads the code of every listed project the way the portal does and
// keeps none of it. The error names the step that failed.
func VerifyProjectCode(ctx context.Context, identityFile string) error {
	if !filepath.IsAbs(identityFile) {
		return ErrProjectCodeVerification
	}
	client, err := projectCodeClient(identityFile)
	if err != nil {
		return ErrProjectCodeVerification
	}
	if err := client.Check(ctx, projectCodePolicy); err != nil {
		return fmt.Errorf("%w at %w", ErrProjectCodeVerification, err)
	}
	return nil
}
