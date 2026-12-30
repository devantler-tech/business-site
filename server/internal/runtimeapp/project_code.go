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
	// This one names our own repositories that may list applications, and lets no customer's in.
	applicationFilesPolicy = "portal-application-files"
)

// linkProjectCode connects the portal to the repositories that each policy names. It does not
// read the identity at startup. Every use reads it again from its confined projection, so it
// can be renewed while the portal runs.
func linkProjectCode(f *identity.Foundation, identityFile string) error {
	if identityFile == "" {
		return nil
	}
	code, err := repositoryClient(identityFile, projectCodePolicy)
	if err != nil || f.LinkProjectCode(code) != nil {
		return ErrConfig
	}
	files, err := repositoryClient(identityFile, applicationFilesPolicy)
	if err != nil || f.LinkApplicationFiles(files) != nil {
		return ErrConfig
	}
	return nil
}

func repositoryClient(identityFile, policy string) (*projectcode.Client, error) {
	if os.Geteuid() <= 0 || os.Getegid() <= 0 {
		return nil, ErrConfig
	}
	token, err := projectcode.Broker(projectCodeBroker, policy, func() (string, error) {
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
	client, err := repositoryClient(identityFile, projectCodePolicy)
	if err != nil {
		return ErrProjectCodeVerification
	}
	if err := client.Check(ctx, projectCodePolicy); err != nil {
		return fmt.Errorf("%w at %w", ErrProjectCodeVerification, err)
	}
	return nil
}
