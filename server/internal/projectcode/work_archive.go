package projectcode

// cspell:words zipball netrc pypirc mappen indeholder koden standardgrenen mappe separat kopi udeladt ændringer ufærdige færdige ligger nogle
// cspell:words tilføje rette designet forklare udføre ændring begyndt gren målet

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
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
	if !c.takeTurn(ctx) {
		return nil, "", nil, false, ErrUnavailable
	}
	defer c.releaseTurn()
	token, head, err := c.begin(ctx, repository)
	if err != nil {
		return nil, "", nil, false, ErrUnavailable
	}
	source := workSource{c, token, "/repos/" + repository + "/", head, maxArchive}
	work, omitted, err := source.selectWork(ctx, paidIDs, pulls)
	if err != nil {
		return nil, "", nil, false, ErrUnavailable
	}
	archive, workRevisions, omitted, err = source.pack(ctx, work, omitted)
	if err != nil || ctx.Err() != nil {
		return nil, "", nil, false, ErrUnavailable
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
		return StepCode
	}
	d.plain -= uint64(len(text))
	w, err := d.writer.Create(folder + "README.txt")
	if err != nil {
		return StepCode
	}
	if _, err := io.WriteString(w, text); err != nil {
		return StepCode
	}
	return nil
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

var (
	npmRegistryKey = regexp.MustCompile("^(?:@[a-z0-9][a-z0-9._-]*:)?registry$")
	// Some registries put credentials in the path. Only admit an HTTPS origin.
	npmRegistryURL = regexp.MustCompile("^https://[a-zA-Z0-9](?:[a-zA-Z0-9.-]*[a-zA-Z0-9])?(?::[0-9]{1,5})?/?$")
)

// Check literal settings with unambiguous INI syntax. Comments with
// assignments can still hold a secret even when npm ignores them.
func checkNPMConfig(content io.Reader) error {
	seen := make(map[string]bool)
	lines := bufio.NewScanner(content)
	for lines.Scan() {
		line := strings.Trim(lines.Text(), " \t")
		if !utf8.ValidString(line) || strings.ContainsAny(line, "\x00\r") {
			return StepCredentials
		}
		if line == "" {
			continue
		}
		if line[0] == '#' || line[0] == ';' {
			if strings.Contains(line, "=") {
				return StepCredentials
			}
			continue
		}
		key, value, assigned := strings.Cut(line, "=")
		key, value = strings.Trim(key, " \t"), strings.Trim(value, " \t")
		if !assigned || seen[key] || !safeNPMSetting(key, value) {
			return StepCredentials
		}
		seen[key] = true
	}
	if lines.Err() != nil {
		return StepCode
	}
	return nil
}

func safeNPMSetting(key, value string) bool {
	if npmRegistryKey.MatchString(key) {
		if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		return npmRegistryURL.MatchString(value)
	}
	switch key {
	case "audit", "engine-strict", "fund", "ignore-scripts", "install-links", "legacy-peer-deps", "package-lock",
		"save-exact", "strict-peer-deps", "workspaces":
		return value == "true" || value == "false"
	}
	return false
}

// Copy regular files only. Rebuild all metadata to leave out comments, names
// and timestamps. Keep only the executable bit from the original mode.
func (d *download) files(ctx context.Context, folder string, archive []byte) error {
	items, err := productFiles(archive)
	if err != nil {
		return StepCode
	}
	seen := make(map[string]bool)
	root, _, _ := strings.Cut(items[0].file.Name, "/")
	for _, item := range items {
		f := item.file
		key := strings.ToLower(item.name)
		if !f.Mode().IsRegular() || seen[key] || f.UncompressedSize64 > d.plain ||
			root == "" || !strings.HasPrefix(f.Name, root+"/") || ctx.Err() != nil {
			return StepCode
		}
		npmConfig := path.Base(key) == ".npmrc"
		privatePath := key
		if npmConfig {
			privatePath = strings.TrimSuffix(key, ".npmrc")
		}
		if privateFile(privatePath) {
			return StepCredentials
		}
		seen[key] = true
		d.plain -= f.UncompressedSize64
		header := zip.FileHeader{Name: folder + item.name, Method: zip.Deflate}
		header.SetMode(0o644 | f.Mode()&0o111)
		w, err := d.writer.CreateHeader(&header)
		if err != nil {
			return StepCode
		}
		if err := copyWorkFile(ctx, f, w, npmConfig); err != nil {
			return err
		}
	}
	return nil
}

func copyWorkFile(ctx context.Context, file *zip.File, target io.Writer, npmConfig bool) error {
	content, err := file.Open()
	if err != nil {
		return StepCode
	}
	input := &archiveScanInput{ctx: ctx, body: content}
	if npmConfig {
		err = checkNPMConfig(io.TeeReader(input, target))
	} else if _, err = io.Copy(target, input); err != nil {
		err = StepCode
	}
	if content.Close() != nil {
		return StepCode
	}
	if err != nil {
		return err
	}
	if input.end != io.EOF {
		return StepCode
	}
	return nil
}

// Compressed sizes include each member's local and central headers. The final
// ZIP writes one end record, with ZIP64 records when the member count needs them.
type archiveSize struct {
	plain      uint64
	compressed int
	members    int
}

func (s archiveSize) add(other archiveSize) archiveSize {
	return archiveSize{s.plain + other.plain, s.compressed + other.compressed, s.members + other.members}
}

func zipEndSize(members int) int {
	const end, end64, locator64 = 22, 56, 20
	if members >= 1<<16-1 {
		return end + end64 + locator64
	}
	return end
}

func (s archiveSize) fits() bool {
	return s.plain <= maxArchive && s.compressed+zipEndSize(s.members) <= maxArchive
}

// A staged part is normalized and scanned before any of its members can enter
// the download. Copying these members raw into the result preserves their sizes.
type archivePart struct {
	size  archiveSize
	files []*zip.File
}

func stagePart(ctx context.Context, plain uint64, write func(*download) error) (archivePart, error) {
	d := download{plain: plain}
	d.writer = zip.NewWriter(&d)
	err := write(&d)
	closeErr := d.writer.Close()
	if err != nil {
		return archivePart{}, err
	}
	if closeErr != nil {
		return archivePart{}, StepCode
	}
	archive := d.data.Bytes()
	if err := checkArchive(ctx, archive); err != nil {
		return archivePart{}, err
	}
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return archivePart{}, StepCode
	}
	size := archiveSize{plain - d.plain, len(archive) - zipEndSize(len(reader.File)), len(reader.File)}
	return archivePart{size, reader.File}, nil
}

func (s *workSource) snapshot(ctx context.Context, folder, revision, note string, plain uint64) (archivePart, error) {
	body, err := s.get(ctx, "zipball/"+revision, maxArchive)
	if err != nil {
		return archivePart{}, StepCode
	}
	return stagePart(ctx, plain, func(d *download) error {
		if note != "" {
			if err := d.note(folder, note); err != nil {
				return err
			}
			folder += "files/"
		}
		return d.files(ctx, folder, body)
	})
}

const handoverIntro = "The default folder holds the code on the default branch. Each folder under unfinished is a separate copy.\n" +
	"Mappen default indeholder koden fra standardgrenen. Hver mappe under unfinished er en separat kopi.\n"

const handoverOmissions = "Finished code is in default/. We left out some unfinished changes.\n" +
	"Den færdige kode ligger i default/. Nogle ufærdige ændringer er udeladt.\n"

func (s *workSource) pack(ctx context.Context, work []change, omitted bool) ([]byte, []string, bool, error) {
	finished, err := s.snapshot(ctx, "default/", s.base, "", maxArchive)
	if err != nil {
		return nil, nil, false, err
	}
	intro := func(text string) (archivePart, error) {
		return stagePart(ctx, maxArchive, func(d *download) error { return d.note("", text) })
	}
	readme, err := intro(handoverIntro)
	if err != nil {
		return nil, nil, false, err
	}
	withOmissions := readme
	if omitted || len(work) > 0 {
		withOmissions, err = intro(handoverOmissions)
		if err != nil {
			return nil, nil, false, err
		}
	}
	if omitted {
		readme = withOmissions
	}

	parts := []archivePart{readme, finished}
	total := finished.size
	var revisions []string
	for _, item := range work {
		reserved := total.add(parts[0].size)
		if !reserved.fits() {
			omitted = true
			parts[0] = withOmissions
			continue
		}
		folder := fmt.Sprintf("unfinished/%03d/", len(revisions)+1)
		part, err := s.snapshot(ctx, folder, item.revision, item.note(), maxArchive-reserved.plain)
		if err != nil || !reserved.add(part.size).fits() {
			omitted = true
			parts[0] = withOmissions
			continue
		}
		total = total.add(part.size)
		parts = append(parts, part)
		revisions = append(revisions, item.revision)
	}
	if !total.add(parts[0].size).fits() || ctx.Err() != nil {
		return nil, nil, false, StepCode
	}

	var d download
	writer := zip.NewWriter(&d)
	for _, part := range parts {
		for _, file := range part.files {
			if ctx.Err() != nil || writer.Copy(file) != nil {
				return nil, nil, false, StepCode
			}
		}
	}
	if writer.Close() != nil || ctx.Err() != nil {
		return nil, nil, false, StepCode
	}
	return d.data.Bytes(), revisions, omitted, nil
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
