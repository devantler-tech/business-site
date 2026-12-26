package webapp

import (
	"bytes"
	"errors"
	"regexp"
)

const releaseMarker = `<span data-release-version="footer" hidden=""></span>`

var stableReleaseVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,14})\.(0|[1-9][0-9]{0,14})\.(0|[1-9][0-9]{0,14})$`)

// ReleaseVersion identifies a stable release. Its zero value omits the footer link.
type ReleaseVersion struct{ number string }

// ParseReleaseVersion accepts the numeric version validated by the publisher.
func ParseReleaseVersion(value string) (ReleaseVersion, error) {
	if !stableReleaseVersion.MatchString(value) {
		return ReleaseVersion{}, errors.New("release version is invalid")
	}
	return ReleaseVersion{number: value}, nil
}

// Tag returns the published Git tag, or an empty string for an unstamped runtime.
func (v ReleaseVersion) Tag() string {
	if v.number == "" {
		return ""
	}
	return "v" + v.number
}

// ChangelogURL returns the public release notes URL when a release is set.
func (v ReleaseVersion) ChangelogURL() string {
	if v.number == "" {
		return ""
	}
	return "https://github.com/devantler-tech/business-site/releases/tag/" + v.Tag()
}

// WithReleaseVersion adds serving metadata to a copy of the validated artifact.
// The signed source files and their digest stay available for artifact checks.
func (a *Artifact) WithReleaseVersion(version ReleaseVersion) (*Artifact, error) {
	if version == (ReleaseVersion{}) {
		return a, nil
	}
	for _, files := range a.versions() {
		for _, name := range []string{"index.html", "da/index.html"} {
			if bytes.Count(files[name], []byte(releaseMarker)) != 1 {
				return nil, ErrArtifact
			}
		}
	}
	result := *a
	// Parts of this anchor are either constant or restricted to ASCII digits and dots.
	result.releaseLink = []byte(`<a class="release-version" href="` + version.ChangelogURL() + `" rel="noreferrer">` + version.Tag() + `</a>`)
	return &result, nil
}
