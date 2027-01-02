package identity

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	maxApplicationFile     = 16 << 10
	maxApplicationsPerFile = 20
	maxApplicationTitle    = 120 // as the portal's own request form
	maxApplicationAddress  = 200
)

var applicationKey = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$`)

var applicationRequiredFields = []string{"key", "title", "product", "address"}
var applicationOptionalFields = []string{"pace"}

// Omitted suggestions mean off. With suggestions enabled, ask before going live
// unless the file explicitly says automatic.
type applicationSuggestions struct {
	Enabled, Automatic bool
}

// parseApplicationFile reads .github/devantler-tech.yaml, where a repository says which
// applications it holds. The file is data that anyone with write access there can change, so
// a file with one mistake registers nothing. The error says where the mistake is and never
// repeats what the file says.
func parseApplicationFile(repository string, raw []byte) ([]internalApplication, error) {
	return parseApplicationList(repository, raw, false)
}

func parseApplicationList(repository string, raw []byte, suggestions bool) ([]internalApplication, error) {
	if len(raw) > maxApplicationFile {
		return nil, errors.New("the file is too large")
	}
	var document, more yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&document); err != nil {
		return nil, errors.New("the file is not valid YAML")
	}
	if err := decoder.Decode(&more); !errors.Is(err, io.EOF) {
		return nil, errors.New("the file must hold one YAML document")
	}
	root := document.Content[0]
	if root.Kind != yaml.MappingNode || len(root.Content) != 2 || root.Content[0].Value != "applications" ||
		root.Content[1].Kind != yaml.SequenceNode {
		return nil, errors.New("the file must hold one list named applications, and nothing else")
	}
	entries := root.Content[1].Content
	if len(entries) > maxApplicationsPerFile {
		return nil, fmt.Errorf("the file must not list more than %d applications", maxApplicationsPerFile)
	}
	applications := make([]internalApplication, 0, len(entries))
	keys := make(map[string]bool, len(entries))
	for _, entry := range entries {
		application, err := parseApplication(repository, entry, suggestions)
		if err != nil {
			return nil, err
		}
		if keys[application.Key] {
			return nil, fmt.Errorf("line %d: another application in this file has the same key", entry.Line)
		}
		keys[application.Key] = true
		applications = append(applications, application)
	}
	return applications, nil
}

func parseApplication(repository string, entry *yaml.Node, suggestions bool) (internalApplication, error) {
	none := internalApplication{}
	if entry.Kind != yaml.MappingNode {
		return none, fmt.Errorf("line %d: an application must have named fields", entry.Line)
	}
	fields := make(map[string]string, len(applicationRequiredFields)+len(applicationOptionalFields))
	var choice *yaml.Node
	for i := 0; i+1 < len(entry.Content); i += 2 {
		name, value := entry.Content[i], entry.Content[i+1]
		if suggestions && name.Kind == yaml.ScalarNode && name.Tag == "!!str" && name.Value == "suggestions" {
			if choice != nil {
				return none, fmt.Errorf("line %d: suggestions is there twice", name.Line)
			}
			choice = value
			continue
		}
		if name.Kind != yaml.ScalarNode || (!slices.Contains(applicationRequiredFields, name.Value) && !slices.Contains(applicationOptionalFields, name.Value)) {
			return none, fmt.Errorf("line %d: this field is not known", name.Line)
		}
		if _, twice := fields[name.Value]; twice {
			return none, fmt.Errorf("line %d: %s is there twice", name.Line, name.Value)
		}
		if value.Kind != yaml.ScalarNode || value.Tag != "!!str" {
			return none, fmt.Errorf("line %d: %s must be a text", value.Line, name.Value)
		}
		fields[name.Value] = value.Value
	}
	for _, name := range applicationRequiredFields {
		if fields[name] == "" {
			return none, fmt.Errorf("line %d: the application has no %s", entry.Line, name)
		}
	}
	application := internalApplication{Key: fields["key"], Title: strings.TrimSpace(fields["title"]), Product: fields["product"],
		Address: fields["address"], Repository: repository, Pace: fields["pace"]}
	if problem := application.problem(); problem != "" {
		return none, fmt.Errorf("line %d: %s", entry.Line, problem)
	}
	if choice != nil {
		if application.Pace == "" {
			return none, fmt.Errorf("line %d: suggestions need pace", choice.Line)
		}
		settings, err := parseApplicationSuggestions(choice)
		if err != nil {
			return none, err
		}
		application.Suggestions = settings
	}
	return application, nil
}

func parseApplicationSuggestions(choice *yaml.Node) (applicationSuggestions, error) {
	var settings applicationSuggestions
	if choice.Kind != yaml.MappingNode || choice.Tag != "!!map" {
		return settings, fmt.Errorf("line %d: suggestions must have named fields", choice.Line)
	}
	seen := map[string]bool{}
	for i := 0; i < len(choice.Content); i += 2 {
		key, value := choice.Content[i], choice.Content[i+1]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || (key.Value != "enabled" && key.Value != "goLive") {
			return settings, fmt.Errorf("line %d: this field under suggestions is not known", key.Line)
		}
		if seen[key.Value] {
			return settings, fmt.Errorf("line %d: %s is there twice", key.Line, key.Value)
		}
		seen[key.Value] = true
		switch key.Value {
		case "enabled":
			if value.Kind != yaml.ScalarNode || value.Tag != "!!bool" || (value.Value != "true" && value.Value != "false") {
				return settings, fmt.Errorf("line %d: use true or false for enabled", value.Line)
			}
			settings.Enabled = value.Value == "true"
		case "goLive":
			if value.Kind != yaml.ScalarNode || value.Tag != "!!str" || (value.Value != "ask" && value.Value != "automatic") {
				return settings, fmt.Errorf("line %d: use ask or automatic for goLive", value.Line)
			}
			settings.Automatic = value.Value == "automatic"
		}
	}
	if !seen["enabled"] {
		return settings, fmt.Errorf("line %d: suggestions must include enabled", choice.Line)
	}
	if settings.Automatic && !settings.Enabled {
		return settings, fmt.Errorf("line %d: automatic needs enabled set to true", choice.Line)
	}
	return settings, nil
}

// problem says what is wrong with an application, or nothing. The products and the Pace
// add-ons are the ones that the portal sells.
func (a internalApplication) problem() string {
	if !applicationKey.MatchString(a.Key) {
		return "key must be 1 to 64 small letters, digits and hyphens, and must not start or end with a hyphen"
	}
	if !validRequestText(a.Title, maxApplicationTitle, false) {
		return fmt.Sprintf("title must be one line of at most %d characters", maxApplicationTitle)
	}
	if _, sold := generatedProposal(a.Product, a.Title, "en", false); !sold {
		return "product is not one that the portal sells"
	}
	if !validApplicationAddress(a.Address) {
		return fmt.Sprintf("address must be a public https address of at most %d characters, without a login, a query or a fragment", maxApplicationAddress)
	}
	if a.Pace != "" && !isPaceAddon(orderAddon{ID: a.Pace}) {
		return "pace is not one that the portal sells"
	}
	return ""
}

func validApplicationAddress(value string) bool {
	address, err := url.Parse(value)
	return err == nil && address.Scheme == "https" && strings.Contains(address.Hostname(), ".") && address.User == nil &&
		address.RawQuery == "" && address.Fragment == "" && validRequestText(value, maxApplicationAddress, false)
}
