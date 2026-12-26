package webapp

import (
	"path"
	"sort"
	"strings"
	"time"
)

// scheduledFolder holds the packaged versions of the site that become visible
// later. No request can name it: publicPath refuses every hidden folder.
const scheduledFolder = ".scheduled"

// scheduledLayout names a version by the UTC second it becomes visible.
const scheduledLayout = "20060102T150405Z"

// scheduledSite is a complete version of the site and the moment it is shown from.
type scheduledSite struct {
	from  time.Time
	files map[string][]byte
}

// scheduledPath splits a packaged file into its scheduled version, if it has one,
// and the path visitors would ask for. Both parts must be valid.
func scheduledPath(name string) (folder, served string, valid bool) {
	if name == scheduledFolder {
		return "", "", true
	}
	rest, scheduled := strings.CutPrefix(name, scheduledFolder+"/")
	if !scheduled {
		return "", name, publicPath(name)
	}
	folder, served, inside := strings.Cut(rest, "/")
	if _, err := time.Parse(scheduledLayout, folder); err != nil {
		return "", "", false
	}
	return folder, served, !inside || publicPath(served)
}

// layOver completes every scheduled version with the unchanged files of the
// ordinary site and orders the versions by time.
func layOver(site map[string][]byte, later map[string]map[string][]byte) ([]scheduledSite, error) {
	versions := make([]scheduledSite, 0, len(later))
	for folder, changed := range later {
		from, err := time.Parse(scheduledLayout, folder)
		if err != nil {
			return nil, ErrArtifact
		}
		files := make(map[string][]byte, len(site)+len(changed))
		for name, data := range site {
			files[name] = data
		}
		for name, data := range changed {
			if path.Ext(name) == ".html" && len(data) == 0 {
				return nil, ErrArtifact
			}
			files[name] = data
		}
		versions = append(versions, scheduledSite{from: from, files: files})
	}
	sort.Slice(versions, func(i, j int) bool { return versions[i].from.Before(versions[j].from) })
	return versions, nil
}

// current is the version of the site visitors may see now. The clock is read for
// every request, so a version appears at its moment without a release or a restart.
func (a *Artifact) current() map[string][]byte {
	files := a.files
	if len(a.scheduled) == 0 {
		return files
	}
	now := a.now()
	for _, site := range a.scheduled {
		if now.Before(site.from) {
			break
		}
		files = site.files
	}
	return files
}

// versions lists the ordinary site and every scheduled version for checks that
// must hold before any of them is shown.
func (a *Artifact) versions() []map[string][]byte {
	all := []map[string][]byte{a.files}
	for _, site := range a.scheduled {
		all = append(all, site.files)
	}
	return all
}
