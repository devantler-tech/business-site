package projectcode

// cspell:words abeoprs AKIA bxox htpasswd kdbx MACOSX ustar Zstandard

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// IntakeUpload is the largest archive a customer can hand in. This repository is a large
// website: 1,700 files that take 31 MB unpacked. The limits leave room for three of them.
const IntakeUpload = 50 << 20

const (
	intakeEntries  = 5000
	intakeUnpacked = 100 << 20
	// The list of 5,000 entries with long names. Without this bound, a list that lies about
	// its length can fill the memory before anyone counts it.
	intakeDirectory = 4 << 20
	intakeNameBytes = 500
	// Enough for one round of cleaning without a page full of names.
	intakeNamed = 10
)

// IntakeReason says why a customer's archive is refused.
type IntakeReason string

const (
	// IntakeTooLarge means that the archive itself is over IntakeUpload.
	IntakeTooLarge IntakeReason = "too-large"
	// IntakeTooManyFiles means more files and folders than we take.
	IntakeTooManyFiles IntakeReason = "too-many-files"
	// IntakeUnpacksTooLarge means that the files take too much room once they are unpacked.
	IntakeUnpacksTooLarge IntakeReason = "unpacks-too-large"
	// IntakeUnreadable means that this is no ZIP archive, or a damaged one.
	IntakeUnreadable IntakeReason = "unreadable"
	// IntakeEmpty means that the archive has no files to take over.
	IntakeEmpty IntakeReason = "empty"
	// IntakeLocked means that a password protects the archive.
	IntakeLocked IntakeReason = "locked"
	// IntakeOutside means a file that would land outside the project's folder.
	IntakeOutside IntakeReason = "outside"
	// IntakeName means a name that computers read differently, or that is used twice.
	IntakeName IntakeReason = "name"
	// IntakeLink means a link or another entry that is neither a file nor a folder.
	IntakeLink IntakeReason = "link"
	// IntakeNested means an archive inside the archive. Office documents are archives too.
	IntakeNested IntakeReason = "nested"
	// IntakeHistory means the version history, which can hold keys that were deleted long ago.
	IntakeHistory IntakeReason = "history"
	// IntakeKeys means files that hold a password or a key, or usually do.
	IntakeKeys IntakeReason = "keys"
)

// IntakeRefusal is an answer for the customer. Files are the customer's own names and stay
// out of Error, which can reach a log.
type IntakeRefusal struct {
	Reason IntakeReason
	Files  []string
}

func (r *IntakeRefusal) Error() string { return "the project was refused: " + string(r.Reason) }

func refuse(reason IntakeReason, files ...string) error {
	return &IntakeRefusal{Reason: reason, Files: files}
}

// Intake names what may be taken over. Nothing else in the archive has been checked.
type Intake struct {
	Files []string
	Bytes int64
}

type intakeLimits struct {
	upload, unpacked, directory int64
	entries                     int
}

// CheckIntake reads a customer's ZIP archive without unpacking or running anything in it.
// An IntakeRefusal says what is wrong with the archive. Any other error means that the
// check itself could not finish and says nothing about the project.
func CheckIntake(ctx context.Context, archive io.ReaderAt, size int64) (Intake, error) {
	return checkIntake(ctx, archive, size, intakeLimits{IntakeUpload, intakeUnpacked, intakeDirectory, intakeEntries})
}

func checkIntake(ctx context.Context, archive io.ReaderAt, size int64, limits intakeLimits) (Intake, error) {
	if size > limits.upload {
		return Intake{}, refuse(IntakeTooLarge)
	}
	source := &intakeSource{ctx: ctx, body: archive, left: limits.directory}
	taken, err := source.check(size, limits)
	if source.failed || ctx.Err() != nil {
		return Intake{}, ErrUnavailable
	}
	if err != nil {
		return Intake{}, err
	}
	return taken, nil
}

var errIntakeSpent = errors.New("the archive reads more than its size")

// intakeSource bounds how much of the archive is read, however often its list points at the
// same bytes. It tells a failed read of our own copy from a damaged archive.
type intakeSource struct {
	ctx    context.Context
	body   io.ReaderAt
	left   int64
	spent  bool
	failed bool
}

func (s *intakeSource) ReadAt(p []byte, offset int64) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	if s.left -= int64(len(p)); s.left < 0 {
		s.spent = true
		return 0, errIntakeSpent
	}
	n, err := s.body.ReadAt(p, offset)
	if err != nil && err != io.EOF {
		s.failed = true
	}
	return n, err
}

func (s *intakeSource) check(size int64, limits intakeLimits) (Intake, error) {
	archive, err := zip.NewReader(s, size)
	switch {
	case s.spent || err == nil && len(archive.File) > limits.entries:
		return Intake{}, refuse(IntakeTooManyFiles)
	case err != nil:
		return Intake{}, refuse(IntakeUnreadable)
	}
	files, err := intakeList(archive.File, limits.unpacked)
	if err != nil {
		return Intake{}, err
	}
	// Every byte belongs to one entry, and the buffers read a little ahead.
	s.left = 2*size + int64(len(files))*intakeHead
	return intakeContents(s.ctx, files, limits.unpacked)
}

// intakeList checks the names, kinds and stated sizes of all entries before any content is read.
func intakeList(entries []*zip.File, unpacked int64) ([]*zip.File, error) {
	var files []*zip.File
	var private []string
	var stated uint64
	paths := make(intakePaths)
	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name, "/")
		if reason := intakePath(name); reason != "" {
			return nil, refuse(reason, entry.Name)
		}
		kind := entry.Mode().Type()
		if kind != 0 && kind != fs.ModeDir {
			return nil, refuse(IntakeLink, name)
		}
		if !paths.add(name, kind == fs.ModeDir) {
			return nil, refuse(IntakeName, name)
		}
		if entry.Flags&1 != 0 {
			return nil, refuse(IntakeLocked)
		}
		if entry.UncompressedSize64 > uint64(unpacked)-stated {
			return nil, refuse(IntakeUnpacksTooLarge)
		}
		stated += entry.UncompressedSize64
		if kind == fs.ModeDir {
			if entry.UncompressedSize64 != 0 {
				return nil, refuse(IntakeUnreadable)
			}
			continue
		}
		if macOnly(name) {
			continue
		}
		if intakePrivate(name) && len(private) < intakeNamed {
			private = append(private, name)
		}
		files = append(files, entry)
	}
	if len(private) > 0 {
		return nil, refuse(IntakeKeys, private...)
	}
	if len(files) == 0 {
		return nil, refuse(IntakeEmpty)
	}
	return files, nil
}

// macOnly names what a Mac adds to every archive. It is left out and never taken over.
func macOnly(name string) bool {
	return strings.HasPrefix(name, "__MACOSX/") || path.Base(name) == ".DS_Store"
}

var driveLetter = regexp.MustCompile(`^[A-Za-z]:`)

func intakePath(name string) IntakeReason {
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) || driveLetter.MatchString(name) {
		return IntakeOutside
	}
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '/' || r == '\\' })
	for _, part := range parts {
		if part == ".." {
			return IntakeOutside
		}
	}
	if name == "." || !fs.ValidPath(name) || !utf8.ValidString(name) || len(name) > intakeNameBytes ||
		strings.ContainsAny(name, `\:`) || strings.ContainsFunc(name, func(r rune) bool { return unicode.Is(unicode.C, r) }) {
		return IntakeName
	}
	for _, part := range parts {
		switch strings.ToLower(strings.TrimRight(part, ". ")) {
		case ".git", ".hg", ".svn":
			return IntakeHistory
		}
		if strings.TrimRight(part, ". ") != part {
			return IntakeName
		}
	}
	return ""
}

type intakeEntry struct {
	name   string
	folder bool
}

// intakePaths holds each path in lower case, because Windows and macOS see "A" and "a" as one.
type intakePaths map[string]intakeEntry

func (p intakePaths) add(name string, folder bool) bool {
	for i, r := range name {
		if r == '/' && !p.keep(name[:i], true) {
			return false
		}
	}
	_, taken := p[strings.ToLower(name)]
	return (folder || !taken) && p.keep(name, folder)
}

func (p intakePaths) keep(name string, folder bool) bool {
	key, entry := strings.ToLower(name), intakeEntry{name, folder}
	if known, ok := p[key]; ok {
		return known == entry
	}
	p[key] = entry
	return true
}

// intakePrivate adds the files where websites usually keep a password to the known ones.
func intakePrivate(name string) bool {
	key := strings.ToLower(name)
	switch path.Base(key) {
	case "wp-config.php", ".htpasswd":
		return true
	}
	switch path.Ext(key) {
	case ".jks", ".keystore", ".kdbx":
		return true
	}
	return privateFile(strings.TrimSuffix(key, ".npmrc"))
}

// A project can hold the keys of more services than the code we deliver ourselves.
var intakeCredential = regexp.MustCompile(
	`\b(AKIA|ASIA)[A-Z0-9]{16}\b` +
		`|\bsk-(ant|proj)-[A-Za-z0-9_-]{20,}` +
		`|\bxox[abeoprs]-[A-Za-z0-9-]{10,}` +
		`|\bnpm_[A-Za-z0-9]{36}\b` +
		`|\bSG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}` +
		`|` + archiveCredential.String(),
)

func intakeContents(ctx context.Context, files []*zip.File, unpacked int64) (Intake, error) {
	left := unpacked
	taken := Intake{Files: make([]string, 0, len(files))}
	var keys []string
	for _, file := range files {
		err := checkIntakeFile(ctx, file, &left)
		if err == StepCredentials {
			keys = append(keys, file.Name)
			if len(keys) == intakeNamed {
				break
			}
			continue
		}
		if err != nil {
			return Intake{}, err
		}
		taken.Files = append(taken.Files, file.Name)
	}
	if len(keys) > 0 {
		return Intake{}, refuse(IntakeKeys, keys...)
	}
	taken.Bytes = unpacked - left
	return taken, nil
}

// intakeHead is enough to recognize an archive by its first bytes.
const intakeHead = 512

func checkIntakeFile(ctx context.Context, file *zip.File, left *int64) error {
	content, err := file.Open()
	if err != nil {
		return refuse(IntakeUnreadable)
	}
	defer func() { _ = content.Close() }() // The scan below already read to the checksum.
	input := &archiveScanInput{ctx: ctx, body: &intakeBudget{content, left}}
	reader := bufio.NewReader(input)
	head, _ := reader.Peek(intakeHead) // A shorter file is fine. The scan reports a failed read.
	if nestedArchive(head) {
		return refuse(IntakeNested, file.Name)
	}
	var found bool
	if strings.EqualFold(path.Base(file.Name), ".npmrc") {
		found = checkNPMConfig(reader) == StepCredentials
	} else {
		found = intakeCredential.MatchReader(reader)
	}
	switch {
	case found:
		return StepCredentials
	case input.end == errIntakeUnpacked:
		return refuse(IntakeUnpacksTooLarge)
	case input.end != io.EOF:
		return refuse(IntakeUnreadable)
	}
	return nil
}

var errIntakeUnpacked = errors.New("the archive unpacks to more than its limit")

// intakeBudget counts what really comes out, whatever size the archive states.
type intakeBudget struct {
	body io.Reader
	left *int64
}

func (b *intakeBudget) Read(p []byte) (int, error) {
	n, err := b.body.Read(p)
	if *b.left -= int64(n); *b.left < 0 {
		return 0, errIntakeUnpacked
	}
	return n, err
}

var archiveStarts = [][]byte{
	[]byte("PK\x03\x04"), []byte("PK\x05\x06"), []byte("PK\x07\x08"), // ZIP
	[]byte("\x1f\x8b"),           // gzip
	[]byte("\xfd7zXZ\x00"),       // xz
	[]byte("7z\xbc\xaf\x27\x1c"), // 7-Zip
	[]byte("Rar!\x1a\x07"),       // RAR
	[]byte("\x28\xb5\x2f\xfd"),   // Zstandard
}

func nestedArchive(head []byte) bool {
	for _, start := range archiveStarts {
		if bytes.HasPrefix(head, start) {
			return true
		}
	}
	const tarMark, bzipMark = 257, 4
	return len(head) > tarMark && bytes.HasPrefix(head[tarMark:], []byte("ustar")) ||
		len(head) > bzipMark && bytes.HasPrefix(head, []byte("BZh")) && bytes.HasPrefix(head[bzipMark:], []byte("1AY&SY"))
}
