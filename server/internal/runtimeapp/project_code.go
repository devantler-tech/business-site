package runtimeapp

// cspell:words projectcode

import (
	"os"

	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/devantler-tech/business-site/server/internal/projectcode"
)

const projectCodeAPI = "https://api.github.com"

// linkProjectCode does not read the token at startup. Every export reads it again from
// its confined projection, so it can be rotated while the portal runs.
func linkProjectCode(f *identity.Foundation, tokenFile string) error {
	if tokenFile == "" {
		return nil
	}
	if os.Geteuid() <= 0 || os.Getegid() <= 0 {
		return ErrConfig
	}
	client, err := projectcode.New(projectCodeAPI, func() (string, error) {
		data, err := projectionBytes(tokenFile)
		if err != nil {
			return "", ErrConfig
		}
		return trimInputLineEnding(string(data)), nil
	}, nil)
	if err != nil || f.LinkProjectCode(client) != nil {
		return ErrConfig
	}
	return nil
}
