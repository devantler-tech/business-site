package projectcode

// cspell:words AKIA Blomster elmth hjørnet htpasswd MACOSX npmjs rundt ustar xoxb Zstandard året

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"testing"
)

var testLimits = intakeLimits{upload: 1 << 20, unpacked: 64 << 10, directory: 128 << 10, entries: 40}

func inspect(t *testing.T, archive []byte) (Intake, error) {
	t.Helper()
	return checkIntake(t.Context(), bytes.NewReader(archive), int64(len(archive)), testLimits)
}

func wantRefusal(t *testing.T, err error, reason IntakeReason, files ...string) {
	t.Helper()
	var refusal *IntakeRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("got %v, want a refusal for %q", err, reason)
	}
	if refusal.Reason != reason || !slices.Equal(refusal.Files, files) {
		t.Fatalf("refused for %q with %q, want %q with %q", refusal.Reason, refusal.Files, reason, files)
	}
	for _, file := range files {
		if strings.Contains(err.Error(), file) {
			t.Fatal("the error text names a customer's file")
		}
	}
}

func TestIntakeTakesAnOrdinaryWebsite(t *testing.T) {
	project := []fixtureFile{
		{"site/index.html", "<h1>Blomster på hjørnet</h1>"},
		{"site/billeder/året rundt.jpg", "\xff\xd8\xff\xe0 not text \x00\x01"},
		{"site/.env.example", "PASSWORD=\n"},
		{"site/.npmrc", "registry=https://registry.npmjs.org/\n"},
		{"site/.gitignore", "node_modules\n"},
	}
	var want []string
	var size int64
	for _, file := range project {
		want = append(want, file.name)
		size += int64(len(file.body))
	}
	got, err := inspect(t, fixtureArchive(t, append(project,
		fixtureFile{"site/", ""},
		fixtureFile{"site/.DS_Store", "added by a Mac"},
		fixtureFile{"__MACOSX/site/._index.html", "added by a Mac"},
	)...))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Files, want) || got.Bytes != size {
		t.Fatalf("took %q with %d bytes", got.Files, got.Bytes)
	}
}

func TestIntakeRefusesNames(t *testing.T) {
	for name, reason := range map[string]IntakeReason{
		"../index.html":          IntakeOutside,
		"site/../../index.html":  IntakeOutside,
		`site\..\..\index.html`:  IntakeOutside,
		"/etc/passwd":            IntakeOutside,
		`\\server\share`:         IntakeOutside,
		"C:/index.html":          IntakeOutside,
		"site//index.html":       IntakeName,
		"./index.html":           IntakeName,
		`site\index.html`:        IntakeName,
		"index.html:hidden":      IntakeName,
		"index.html ":            IntakeName,
		"folder./index.html":     IntakeName,
		"fil\x91.html":           IntakeName,
		"fil\u202elmth.html":     IntakeName,
		"new\nline":              IntakeName,
		strings.Repeat("a", 501): IntakeName,
		".git/config":            IntakeHistory,
		"site/.GIT/HEAD":         IntakeHistory,
		"site/.git./HEAD":        IntakeHistory,
		"site/.svn/entries":      IntakeHistory,
	} {
		_, err := inspect(t, fixtureArchive(t, fixtureFile{"index.html", ""}, fixtureFile{name, ""}))
		wantRefusal(t, err, reason, name)
	}
}

func TestIntakeRefusesTwoReadingsOfOnePath(t *testing.T) {
	for _, names := range [][2]string{
		{"index.html", "index.html"}, {"index.html", "INDEX.html"}, {"a/one", "A/two"},
		{"site", "site/index.html"}, {"site/index.html", "site"},
	} {
		_, err := inspect(t, fixtureArchive(t, fixtureFile{names[0], ""}, fixtureFile{names[1], ""}))
		wantRefusal(t, err, IntakeName, names[1])
	}
	if _, err := inspect(t, fixtureArchive(t, fixtureFile{"a/one", ""}, fixtureFile{"a/", ""}, fixtureFile{"a/two", ""})); err != nil {
		t.Fatalf("a folder listed after its file was refused: %v", err)
	}
}

type createEntry func(*zip.Writer, *zip.FileHeader) (io.Writer, error)

func entryArchive(t *testing.T, create createEntry, header *zip.FileHeader, body string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	f, err := create(w, header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, body); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestIntakeRefusesLinks(t *testing.T) {
	for _, mode := range []fs.FileMode{fs.ModeSymlink, fs.ModeNamedPipe, fs.ModeDevice} {
		header := &zip.FileHeader{Name: "site/link"}
		header.SetMode(mode | 0o777)
		_, err := inspect(t, entryArchive(t, (*zip.Writer).CreateHeader, header, "/etc/passwd"))
		wantRefusal(t, err, IntakeLink, "site/link")
	}
}

func TestIntakeRefusesNestedArchives(t *testing.T) {
	inner := string(fixtureArchive(t, fixtureFile{"secret.txt", "hidden"}))
	for kind, body := range map[string]string{
		"zip": inner, "empty zip": string(fixtureArchive(t)), "gzip": "\x1f\x8b\x08", "bzip2": "BZh91AY&SY",
		"xz": "\xfd7zXZ\x00", "7-Zip": "7z\xbc\xaf\x27\x1c", "RAR": "Rar!\x1a\x07\x01", "Zstandard": "\x28\xb5\x2f\xfd",
		"tar": strings.Repeat("\x00", 257) + "ustar\x0000",
	} {
		t.Run(kind, func(t *testing.T) {
			_, err := inspect(t, fixtureArchive(t, fixtureFile{"index.html", ""}, fixtureFile{"photo.jpg", body}))
			wantRefusal(t, err, IntakeNested, "photo.jpg")
		})
	}
	if _, err := inspect(t, fixtureArchive(t, fixtureFile{"notes.txt", "BZh is how a bzip2 file starts"})); err != nil {
		t.Fatalf("a text was taken for an archive: %v", err)
	}
}

func TestIntakeNamesEveryFileWithAKey(t *testing.T) {
	for _, name := range []string{
		".env", "api/.env.production", "wp/WP-Config.php", ".htpasswd", "android/release.jks", "ssl/site.key", ".ssh/config",
	} {
		_, err := inspect(t, fixtureArchive(t, fixtureFile{"index.html", ""}, fixtureFile{name, "x"}, fixtureFile{".aws/config", ""}))
		wantRefusal(t, err, IntakeKeys, name, ".aws/config")
	}

	var files []fixtureFile
	var names []string
	for i, body := range []string{
		"-----BEGIN RSA " + "PRIVATE KEY-----", "ghp_" + strings.Repeat("x", 36), "sk_live_" + strings.Repeat("x", 24),
		"AKIA" + strings.Repeat("X", 16), "sk-ant-" + strings.Repeat("x", 24), "xoxb-" + strings.Repeat("1", 12),
		"npm_" + strings.Repeat("x", 36), "SG." + strings.Repeat("x", 22) + "." + strings.Repeat("y", 43),
		"mysql://" + "shop:fictional@db.example.invalid/shop",
	} {
		// The key starts far enough into the file to cross the reader's buffer.
		name := fmt.Sprintf("file-%d.txt", i)
		files = append(files, fixtureFile{name, strings.Repeat(" ", 4090) + body + "\n"})
		names = append(names, name)
	}
	files = append(files, fixtureFile{"app/.npmrc", "//registry.npmjs.org/:_authToken=fictional"}, fixtureFile{"clean.txt", "no key"})
	_, err := inspect(t, fixtureArchive(t, files...))
	wantRefusal(t, err, IntakeKeys, append(names, "app/.npmrc")...)
}

func TestIntakeNamesAtMostTenFiles(t *testing.T) {
	for _, private := range []bool{true, false} {
		var files []fixtureFile
		for i := range 12 {
			name := fmt.Sprintf("%d.txt", i)
			if private {
				name = fmt.Sprintf("%d/.env", i)
			}
			files = append(files, fixtureFile{name, "ghp_" + strings.Repeat("x", 36)})
		}
		_, err := inspect(t, fixtureArchive(t, files...))
		var refusal *IntakeRefusal
		if !errors.As(err, &refusal) || refusal.Reason != IntakeKeys || len(refusal.Files) != 10 {
			t.Fatalf("got %v", err)
		}
	}
}

func TestIntakeLimits(t *testing.T) {
	files := make([]fixtureFile, testLimits.entries)
	for i := range files {
		files[i].name = fmt.Sprint(i)
	}
	if _, err := inspect(t, fixtureArchive(t, files...)); err != nil {
		t.Fatalf("the largest number of files was refused: %v", err)
	}
	_, err := inspect(t, fixtureArchive(t, append(files, fixtureFile{"one more", ""})...))
	wantRefusal(t, err, IntakeTooManyFiles)

	half := strings.Repeat("0", int(testLimits.unpacked/2))
	if _, err := inspect(t, fixtureArchive(t, fixtureFile{"a", half}, fixtureFile{"b", half})); err != nil {
		t.Fatalf("the largest unpacked size was refused: %v", err)
	}
	_, err = inspect(t, fixtureArchive(t, fixtureFile{"a", half}, fixtureFile{"b", half + "0"}))
	wantRefusal(t, err, IntakeUnpacksTooLarge)

	_, err = CheckIntake(t.Context(), bytes.NewReader(nil), IntakeUpload+1)
	wantRefusal(t, err, IntakeTooLarge)
}

// Change one 32-bit field in the central directory's first entry.
func patchEntry(t *testing.T, archive []byte, field int, value uint32) []byte {
	t.Helper()
	at := bytes.Index(archive, []byte("PK\x01\x02"))
	if at < 0 {
		t.Fatal("the fixture has no list of files")
	}
	changed := bytes.Clone(archive)
	binary.LittleEndian.PutUint32(changed[at+field:], value)
	return changed
}

func TestIntakeRefusesArchivesThatLie(t *testing.T) {
	const statedSize, compressedSize, checksum = 24, 20, 16
	big := fixtureArchive(t, fixtureFile{"a", strings.Repeat("0", int(testLimits.unpacked)+1)})
	_, err := inspect(t, patchEntry(t, big, statedSize, 1))
	var refusal *IntakeRefusal
	if !errors.As(err, &refusal) || refusal.Reason != IntakeUnreadable && refusal.Reason != IntakeUnpacksTooLarge {
		t.Fatalf("a file larger than it states: %v", err)
	}

	small := fixtureArchive(t, fixtureFile{"a", "content"})
	for field, value := range map[int]uint32{statedSize: 3, compressedSize: 2, checksum: 1} {
		_, err := inspect(t, patchEntry(t, small, field, value))
		wantRefusal(t, err, IntakeUnreadable)
	}

	// The end record can state any number of files. The list itself decides.
	files := make([]fixtureFile, 3000)
	for i := range files {
		files[i].name = fmt.Sprintf("%040d", i)
	}
	many := fixtureArchive(t, files...)
	end := bytes.LastIndex(many, []byte("PK\x05\x06"))
	binary.LittleEndian.PutUint16(many[end+8:], 1)
	binary.LittleEndian.PutUint16(many[end+10:], 1)
	_, err = inspect(t, many)
	wantRefusal(t, err, IntakeTooManyFiles)
}

func TestIntakeReadsEachByteOnce(t *testing.T) {
	// Forty entries that share one compressed body, so the archive reads far more than its size.
	body := strings.Repeat("\x00\x00\x00\xff\xff", 12000) + "\x01\x00\x00\xff\xff" // Empty deflate blocks.
	archive := entryArchive(t, (*zip.Writer).CreateRaw,
		&zip.FileHeader{Name: "0", Method: zip.Deflate, CompressedSize64: uint64(len(body))}, body)
	list := bytes.LastIndex(archive, []byte("PK\x01\x02"))
	end := bytes.LastIndex(archive, []byte("PK\x05\x06"))
	entry, tail := bytes.Clone(archive[list:end]), bytes.Clone(archive[end:])
	archive = archive[:list:list]
	const nameAt, names = 46, "0123456789abcdefghijklmnopqrstuvwxyz+-=_"
	copies := uint16(len(names))
	for i := range copies {
		entry[nameAt] = names[i] // The local header keeps "0", which nothing reads.
		archive = append(archive, entry...)
	}
	binary.LittleEndian.PutUint16(tail[8:], copies)
	binary.LittleEndian.PutUint16(tail[10:], copies)
	binary.LittleEndian.PutUint32(tail[12:], uint32(copies)*uint32(len(entry)))
	_, err := inspect(t, append(archive, tail...))
	wantRefusal(t, err, IntakeUnreadable)
}

func TestIntakeRefusesOtherFiles(t *testing.T) {
	_, err := inspect(t, []byte("this is a picture"))
	wantRefusal(t, err, IntakeUnreadable)
	_, err = inspect(t, fixtureArchive(t))
	wantRefusal(t, err, IntakeEmpty)
	_, err = inspect(t, fixtureArchive(t, fixtureFile{"site/", ""}, fixtureFile{"site/.DS_Store", "x"}))
	wantRefusal(t, err, IntakeEmpty)
	_, err = inspect(t, entryArchive(t, (*zip.Writer).CreateHeader, &zip.FileHeader{Name: "index.html", Flags: 1}, "x"))
	wantRefusal(t, err, IntakeLocked)
}

type brokenDisk struct{ io.ReaderAt }

func (brokenDisk) ReadAt([]byte, int64) (int, error) { return 0, errors.New("disk failed") }

func TestIntakeDoesNotBlameTheCustomerForOurFailure(t *testing.T) {
	if _, err := CheckIntake(t.Context(), brokenDisk{}, 1000); err != ErrUnavailable {
		t.Fatalf("a failed read: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	archive := fixtureArchive(t, fixtureFile{"index.html", "x"})
	if _, err := CheckIntake(ctx, bytes.NewReader(archive), int64(len(archive))); err != ErrUnavailable {
		t.Fatalf("a cancelled check: %v", err)
	}
}
