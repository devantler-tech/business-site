package identity

import (
	"errors"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

const applicationFileSchemaComment = "# yaml-language-server: $schema=https://devantler.tech/schemas/devantler-tech.schema.json\n"

var starterKeySeparators = regexp.MustCompile(`[^a-z0-9]+`)

type starterApplication struct {
	Key     string `yaml:"key"`
	Title   string `yaml:"title"`
	Product string `yaml:"product"`
	Address string `yaml:"address"`
}

// repositoryStarterFile prepares one declaration for a repository from the verified list.
func repositoryStarterFile(repository, title, product, address string) (string, error) {
	_, name, _ := strings.Cut(repository, "/")
	key := strings.Trim(starterKeySeparators.ReplaceAllString(strings.ToLower(name), "-"), "-")
	key = strings.TrimRight(key[:min(len(key), 64)], "-")
	if key == "" {
		key = "application"
	}

	document := struct {
		Applications []starterApplication `yaml:"applications"`
	}{Applications: []starterApplication{{Key: key, Title: title, Product: product, Address: address}}}
	raw, err := yaml.Marshal(document)
	if err != nil {
		return "", errors.New("the starter file could not be written")
	}
	file := applicationFileSchemaComment + string(raw)
	if _, err := parseApplicationFile(repository, []byte(file)); err != nil {
		return "", err
	}
	return file, nil
}
