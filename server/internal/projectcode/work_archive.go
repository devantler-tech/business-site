package projectcode

// cspell:words zipball netrc pypirc mappen indeholder koden standardgrenen mappe separat kopi udeladt ændringer ufærdige hørte
// cspell:words tilføje rette designet forklare udføre ændring begyndt gren målet

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// ExportWithWork adds only work the caller has linked to this paid project.
// The default revision and ordered work revisions form the download receipt.
func (c *Client) ExportWithWork(ctx context.Context, repository string, paidIDs []string, pulls []int) (archive []byte, revision string, workRevisions []string, omitted bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if ctx.Err() != nil || !repositoryName.MatchString(repository) || (len(paidIDs) == 0 && len(pulls) > 0) {
		return nil, "", nil, false, ErrUnavailable
	}
	for _, id := range paidIDs {
		if !workID.MatchString(id) {
			return nil, "", nil, false, ErrUnavailable
		}
	}
	select {
	case c.turn <- struct{}{}:
		defer func() { <-c.turn }()
	case <-ctx.Done():
		return nil, "", nil, false, ErrUnavailable
	}
	token, head, err := c.begin(ctx, repository)
	if err != nil {
		return nil, "", nil, false, ErrUnavailable
	}
	source := workSource{c, token, "/repos/" + repository + "/", head, maxArchive}
	work, omitted, err := source.selectWork(ctx, paidIDs, pulls)
	if err != nil {
		return nil, "", nil, false, ErrUnavailable
	}
	archive, err = source.pack(ctx, work, omitted)
	if err != nil || checkArchive(ctx, archive) != nil || ctx.Err() != nil {
		return nil, "", nil, false, ErrUnavailable
	}
	for _, item := range work {
		workRevisions = append(workRevisions, item.revision)
	}
	return archive, head, workRevisions, omitted, nil
}

// Limit the result while writing, including ZIP headers and the directory.
// The separate plain file budget also bounds decompression and scanning.
type download struct {
	data   bytes.Buffer
	writer *zip.Writer
	plain  uint64
}

func (d *download) Write(p []byte) (int, error) {
	if len(p) > maxArchive-d.data.Len() {
		return 0, ErrUnavailable
	}
	return d.data.Write(p)
}

func (d *download) note(folder, text string) error {
	if uint64(len(text)) > d.plain {
		return ErrUnavailable
	}
	d.plain -= uint64(len(text))
	w, err := d.writer.Create(folder + "README.txt")
	if err != nil {
		return ErrUnavailable
	}
	_, err = io.WriteString(w, text)
	return err
}

// Common private files can hold credentials outside the formats the scanner recognizes.
func privateFile(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		switch part {
		case ".git", ".ssh", ".aws", ".kube", ".gnupg", ".docker", ".netrc", ".npmrc", ".pypirc",
			"credentials.json", "id_rsa", "id_ecdsa", "id_ed25519", ".env":
			return true
		case ".env.example", ".env.sample", ".env.template":
			continue
		}
		if strings.HasPrefix(part, ".env.") || strings.HasSuffix(part, ".key") ||
			strings.HasSuffix(part, ".p12") || strings.HasSuffix(part, ".pfx") ||
			strings.TrimRight(part, ". ") != part || strings.ContainsAny(part, ":\x00") {
			return true
		}
	}
	return false
}

// Copy regular files only. Rebuild all metadata to leave out comments, names
// and timestamps. Keep only the executable bit from the original mode.
func (d *download) files(ctx context.Context, folder string, archive []byte) error {
	items, err := productFiles(archive)
	if err != nil {
		return err
	}
	seen := make(map[string]bool)
	root, _, _ := strings.Cut(items[0].file.Name, "/")
	for _, item := range items {
		f := item.file
		key := strings.ToLower(item.name)
		if slices.ContainsFunc(strings.Split(key, "/"), func(part string) bool { return slices.Contains(ours, part) }) {
			continue
		}
		if !f.Mode().IsRegular() || seen[key] || f.UncompressedSize64 > d.plain ||
			root == "" || !strings.HasPrefix(f.Name, root+"/") || privateFile(key) || ctx.Err() != nil {
			return ErrUnavailable
		}
		seen[key] = true
		d.plain -= f.UncompressedSize64
		header := zip.FileHeader{Name: folder + item.name, Method: zip.Deflate}
		header.SetMode(0o644 | f.Mode()&0o111)
		w, err := d.writer.CreateHeader(&header)
		if err != nil {
			return err
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		_, err = io.Copy(w, &archiveScanInput{ctx: ctx, body: r})
		if r.Close() != nil || err != nil {
			return ErrUnavailable
		}
	}
	return nil
}

func (s *workSource) pack(ctx context.Context, work []change, omitted bool) ([]byte, error) {
	d := download{plain: maxArchive}
	d.writer = zip.NewWriter(&d)
	intro := "The default folder holds the code on the default branch. Each folder under unfinished is a separate copy.\n" +
		"Mappen default indeholder koden fra standardgrenen. Hver mappe under unfinished er en separat kopi.\n"
	if omitted {
		intro += "We left out changes where we could not confirm they were still open and belonged to this project.\n" +
			"Vi har udeladt ændringer, når vi ikke kunne bekræfte, at de var ufærdige og hørte til dette projekt.\n"
	}
	if d.note("", intro) != nil {
		return nil, ErrUnavailable
	}
	snapshot := func(folder, revision string) error {
		body, err := s.get(ctx, "zipball/"+revision, maxArchive)
		if err != nil {
			return err
		}
		return d.files(ctx, folder, body)
	}
	if snapshot("default/", s.base) != nil {
		return nil, ErrUnavailable
	}
	for i, item := range work {
		folder := fmt.Sprintf("unfinished/%03d/", i+1)
		if d.note(folder, item.note()) != nil || snapshot(folder+"files/", item.revision) != nil {
			return nil, ErrUnavailable
		}
	}
	if d.writer.Close() != nil {
		return nil, ErrUnavailable
	}
	return d.data.Bytes(), nil
}

// Fixed summaries keep names, branch text and private discussions out of the notes.
var workPurposes = map[string]string{
	"feature": "add a feature.\nMålet var at tilføje en funktion.",
	"fix":     "fix a problem.\nMålet var at rette en fejl.",
	"design":  "change the design.\nMålet var at ændre designet.",
	"tests":   "test the project.\nMålet var at teste projektet.",
	"docs":    "explain how to use the project.\nMålet var at forklare, hvordan projektet bruges.",
	"":        "make a requested change to the project.\nMålet var at udføre en ønsket ændring af projektet.",
}

func (c change) note() string {
	progress := "Work has started on a separate branch.\nArbejdet er begyndt på en separat gren."
	if c.review {
		progress = "The change was submitted for review.\nÆndringen er sendt til gennemgang."
	}
	return "The aim was to " + workPurposes[c.purpose] + "\n\n" + progress + "\n"
}
