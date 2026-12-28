package runtimeapp

import (
	"os"

	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/devantler-tech/business-site/server/internal/projectcode"
)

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
	if os.Geteuid() <= 0 || os.Getegid() <= 0 {
		return ErrConfig
	}
	token, err := projectcode.Broker(projectCodeBroker, projectCodePolicy, func() (string, error) {
		data, err := projectionBytes(identityFile)
		if err != nil {
			return "", ErrConfig
		}
		return trimInputLineEnding(string(data)), nil
	}, nil)
	if err != nil {
		return ErrConfig
	}
	client, err := projectcode.New(projectCodeAPI, token, nil)
	if err != nil || f.LinkProjectCode(client) != nil {
		return ErrConfig
	}
	return nil
}
