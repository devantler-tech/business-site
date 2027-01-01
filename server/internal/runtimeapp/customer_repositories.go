package runtimeapp

import (
	"os"
	"path/filepath"

	"github.com/devantler-tech/business-site/server/internal/customerapp"
	"github.com/devantler-tech/business-site/server/internal/identity"
)

const customerGitHub = "https://github.com"

// readCustomerAppFile accepts the App only where customers and their directory are.
func readCustomerAppFile(getenv func(string) string, directory customerDirectoryConfig, profile string) (string, error) {
	file := getenv("PORTAL_GITHUB_APP_PROJECTION_FILE")
	if file != "" && (profile != "production" || directory == (customerDirectoryConfig{}) || !filepath.IsAbs(file)) {
		return "", ErrConfig
	}
	return file, nil
}

// linkCustomerRepositories reads the App once, at startup. A restart takes up a new key.
func linkCustomerRepositories(f *identity.Foundation, directory customerDirectoryConfig, file string) error {
	if file == "" {
		return nil
	}
	if os.Geteuid() <= 0 || os.Getegid() <= 0 {
		return ErrConfig
	}
	var settings customerapp.Settings
	if !readPrivateJSONProjection(file, &settings) {
		return ErrConfig
	}
	customers, err := directory.client(nil)
	if err != nil {
		return ErrConfig
	}
	linked, err := customerapp.New(settings, projectCodeAPI, customerGitHub, customers)
	if err != nil || f.LinkCustomerRepositories(linked) != nil {
		return ErrConfig
	}
	return nil
}
