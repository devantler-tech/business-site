// Project the site's locked Danish dictionary into a standalone npm install.
package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	dictionary      = "@cspell/dict-da-dk"
	dictionaryEntry = "node_modules/" + dictionary
)

var stableVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: megalinter-dictionary-lock ROOT OUTPUT")
		os.Exit(2)
	}
	if err := projectLock(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func projectLock(root, output string) error {
	var manifest struct {
		DevDependencies map[string]string
	}
	if err := readJSON(filepath.Join(root, "package.json"), &manifest); err != nil {
		return err
	}
	version := manifest.DevDependencies[dictionary]
	var source struct {
		Packages map[string]json.RawMessage
	}
	if err := readJSON(filepath.Join(root, "package-lock.json"), &source); err != nil {
		return err
	}
	locked := source.Packages[dictionaryEntry]
	var entry struct {
		Version, Resolved, Integrity string
		Dependencies                 json.RawMessage
		OptionalDependencies         json.RawMessage
		PeerDependencies             json.RawMessage
	}
	if err := json.Unmarshal(locked, &entry); err != nil {
		return fmt.Errorf("decode the locked spelling dictionary: %w", err)
	}
	expectedURL := "https://registry.npmjs.org/" + dictionary + "/-/dict-da-dk-" + version + ".tgz"
	digestText, hasSHA512 := strings.CutPrefix(entry.Integrity, "sha512-")
	digest, digestErr := base64.StdEncoding.DecodeString(digestText)
	if !stableVersion.MatchString(version) || entry.Version != version || entry.Resolved != expectedURL ||
		!hasSHA512 || digestErr != nil || len(digest) != 64 ||
		entry.Dependencies != nil || entry.OptionalDependencies != nil || entry.PeerDependencies != nil {
		return errors.New("the site's spelling dictionary must be a locked npm data package with integrity")
	}

	dependencies := map[string]string{dictionary: version}
	project := map[string]any{"devDependencies": dependencies}
	lock := map[string]any{
		"lockfileVersion": 3,
		"packages":        map[string]any{"": project, dictionaryEntry: locked},
	}
	if err := writeJSON(filepath.Join(output, "package.json"), project); err != nil {
		return err
	}
	return writeJSON(filepath.Join(output, "package-lock.json"), lock)
}

func readJSON(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("decode %s: %w", filepath.Base(path), err)
	}
	return nil
}

func writeJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}
