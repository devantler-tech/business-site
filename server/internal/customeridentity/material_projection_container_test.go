//go:build integration

package customeridentity

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMaterialProjectionContainerArchive retains a real child directory's metadata at Docker extraction.
func TestMaterialProjectionContainerArchive(t *testing.T) {
	for _, phase := range []string{"init", "setup", "setup-mail", "serve", dexServePhase} {
		t.Run(phase, func(t *testing.T) {
			input, _ := materialProjectionFixture(t, phase)
			projectionMust(t, os.Chmod(input, 0777))
			group := projectionContainerID(phase)
			data := projectionInputArchive(t, input, group)
			header, err := tar.NewReader(bytes.NewReader(data)).Next()
			projectionMust(t, err)
			// Extraction deliberately ignores metadata on an existing destination's dot entry.
			if header.Name != "input" || header.Typeflag != tar.TypeDir || header.Mode != 0777 || header.Uid != 0 || header.Gid != group {
				t.Fatal("archive lacks the independently owned projection directory")
			}
			projectionAssertCopied(t, input, data, group)
		})
	}
}

// TestMaterialProjectionContainer executes the actual packaged non-root application on Linux mounts.
func TestMaterialProjectionContainer(t *testing.T) {
	image := os.Getenv("PORTAL_IDENTITY_CONTAINER_IMAGE")
	if !projectionContainerImageAllowed(image) {
		t.Fatal("select a source-test image or the verified publication digest")
	}
	for _, phase := range []string{"init", "setup", "setup-mail", "serve", dexServePhase} {
		input, _ := materialProjectionFixture(t, phase)
		projectionMust(t, os.Chmod(input, 0777))
		owner := projectionContainerID(phase)
		uid := strconv.Itoa(owner)
		archive := projectionInputArchive(t, input, owner)
		volumeBytes, err := projectionDocker(nil, "volume", "create")
		projectionMust(t, err)
		volume := strings.TrimSpace(string(volumeBytes))
		if len(volume) != 64 || strings.Trim(volume, "0123456789abcdef") != "" {
			t.Fatal("invalid owned volume identity")
		}
		t.Cleanup(func() {
			if _, e := projectionDocker(nil, "volume", "rm", volume); e != nil {
				t.Error("owned identity volume cleanup failed")
			}
		})
		carrierBytes, err := projectionDocker(nil, "create", "--network=none", "--mount", "type=volume,source="+volume+",target=/projection", image, "--version")
		projectionMust(t, err)
		carrier := strings.TrimSpace(string(carrierBytes))
		if len(carrier) != 64 || strings.Trim(carrier, "0123456789abcdef") != "" {
			t.Fatal("invalid owned carrier identity")
		}
		t.Cleanup(func() {
			if carrier != "" {
				if _, e := projectionDocker(nil, "rm", carrier); e != nil {
					t.Error("owned identity carrier cleanup failed")
				}
			}
		})
		// The carrier never starts. Copying an archive applies numeric ownership without a privileged process.
		if _, err := projectionDocker(archive, "cp", "-", carrier+":/projection"); err != nil {
			t.Fatal("identity fixture copy failed")
		}
		actual, err := projectionDocker(nil, "cp", carrier+":/projection/input", "-")
		projectionMust(t, err)
		projectionAssertCopied(t, input, actual, owner)
		if _, err := projectionDocker(nil, "rm", carrier); err != nil {
			t.Fatal("owned identity carrier cleanup failed")
		}
		carrier = ""
		for _, readOnly := range []bool{true, false} {
			mode := "writable"
			mount := "type=volume,source=" + volume + ",target=/projection"
			if readOnly {
				mode = "read-only"
				mount += ",readonly"
			}
			passed := t.Run(phase+"/"+mode, func(t *testing.T) {
				args := []string{"create", "--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=128", "--memory=256m", "--cpus=1", "--user", uid + ":" + uid, "--mount", mount, "--tmpfs", "/output:rw,noexec,nosuid,nodev,size=1m,uid=" + uid + ",gid=" + uid + ",mode=0700", image, "--identity-materialize", "--identity-phase", phase, "--identity-projection", "/projection/input", "--identity-output", "/output/phase"}
				containerBytes, err := projectionDocker(nil, args...)
				projectionMust(t, err)
				container := strings.TrimSpace(string(containerBytes))
				if len(container) != 64 || strings.Trim(container, "0123456789abcdef") != "" {
					t.Fatal("invalid owned identity container")
				}
				// If the attached client times out, remove this container before removing its volume.
				t.Cleanup(func() {
					if _, err := projectionDocker(nil, "rm", "--force", container); err != nil {
						t.Errorf("owned identity container cleanup failed: %v", err)
					}
				})
				output, err := projectionDocker(nil, "start", "--attach", container)
				if errors.Is(err, context.DeadlineExceeded) {
					t.Fatal(err)
				}
				if readOnly {
					if err != nil || string(output) != "customer identity phase prepared\n" {
						t.Fatal("actual restricted image refused the kernel read-only projection")
					}
				} else {
					var exit *exec.ExitError
					if !errors.As(err, &exit) || exit.ExitCode() != 1 || len(output) != 0 || string(exit.Stderr) != "customer identity phase preparation refused\n" {
						t.Fatal("actual restricted image accepted or misreported the writable projection")
					}
				}
			})
			if !passed {
				return
			}
		}
	}
}

// projectionContainerID matches each native service's numeric file owner.
func projectionContainerID(phase string) int {
	if phase == dexServePhase {
		return 65534
	}
	return 65532
}

func projectionContainerImageAllowed(image string) bool {
	if image == "business-site:test" || image == "business-site:production-test" {
		return true
	}
	digest, published := strings.CutPrefix(image, "ghcr.io/devantler-tech/business-site@sha256:")
	return published && len(digest) == 64 && strings.Trim(digest, "0123456789abcdef") == ""
}

// TestMaterialProjectionContainerImage admits the publisher's exact digest shape without accepting mutable tags.
func TestMaterialProjectionContainerImage(t *testing.T) {
	const digest = "ghcr.io/devantler-tech/business-site@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for _, image := range []string{"business-site:test", "business-site:production-test", digest} {
		if !projectionContainerImageAllowed(image) {
			t.Errorf("refused an actual smoke caller image: %q", image)
		}
	}
	for _, image := range []string{
		"", "business-site:latest", "ghcr.io/devantler-tech/business-site:staging-123-2",
		strings.Replace(digest, "business-site@", "business-site-other@", 1),
		strings.Replace(digest, "devantler-tech/", "another-owner/", 1),
		strings.Replace(digest, "ghcr.io/", "ghcr.io.example/", 1),
		digest[:len(digest)-1], digest + "0", digest + "\n",
		strings.Replace(digest, "abcdef", "ABCDEF", 1),
		strings.Replace(digest, "f", "g", 1),
	} {
		if projectionContainerImageAllowed(image) {
			t.Errorf("accepted an unbound or malformed image: %q", image)
		}
	}
}

// projectionInputArchive preserves the closed fictional fixture with explicit Linux ownership.
func projectionInputArchive(t *testing.T, input string, group int) []byte {
	t.Helper()
	var data bytes.Buffer
	writer := tar.NewWriter(&data)
	err := filepath.WalkDir(input, func(filename string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		link := ""
		if info.Mode()&os.ModeSymlink != 0 {
			link, err = os.Readlink(filename)
			if err != nil {
				return err
			}
		}
		header, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			header.Mode = 0777
		}
		header.Name, err = filepath.Rel(input, filename)
		if err != nil {
			return err
		}
		// A named child is created with these attributes; Docker ignores an existing dot root.
		header.Name = filepath.Join("input", header.Name)
		header.Uid, header.Gid = 0, group
		if err := writer.WriteHeader(header); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		contents, err := os.ReadFile(filename)
		if err != nil {
			return err
		}
		_, err = writer.Write(contents)
		return err
	})
	projectionMust(t, err)
	projectionMust(t, writer.Close())
	return data.Bytes()
}

// projectionAssertCopied reads actual daemon archive bytes and metadata before executing the image.
func projectionAssertCopied(t *testing.T, input string, data []byte, group int) {
	t.Helper()
	expectedMembers := map[string]os.FileInfo{}
	projectionMust(t, filepath.WalkDir(input, func(filename string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, err := filepath.Rel(input, filename)
		if err != nil {
			return err
		}
		expectedMembers[name], err = entry.Info()
		return err
	}))
	reader := tar.NewReader(bytes.NewReader(data))
	observed := map[string]bool{}
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		projectionMust(t, err)
		if header.Name != "input" && header.Name != "input/" && !strings.HasPrefix(header.Name, "input/") {
			t.Fatal("copied fixture member is outside its named root")
		}
		name := strings.TrimSuffix(strings.TrimPrefix(header.Name, "input/"), "/")
		if name == "input" || name == "" {
			name = "."
		}
		if observed[name] {
			t.Fatal("duplicate copied fixture member")
		}
		info, allowed := expectedMembers[name]
		if !allowed {
			t.Fatal("unexpected copied fixture member")
		}
		observed[name] = true
		link := info.Mode()&os.ModeSymlink != 0
		mode := info.Mode().Perm()
		if link {
			// Linux always reports 0777 for ordinary symbolic links.
			mode = 0777
		}
		if header.Uid != 0 || header.Gid != group || header.FileInfo().Mode()&os.ModeType != info.Mode()&os.ModeType || os.FileMode(header.Mode).Perm() != mode {
			t.Fatal("actual copied fixture lost its ownership or mode")
		}
		if link {
			target, e := os.Readlink(filepath.Join(input, name))
			projectionMust(t, e)
			if header.Linkname != target {
				t.Fatal("copied fixture link target differs")
			}
		}
		if info.Mode().IsRegular() {
			actual, e := io.ReadAll(io.LimitReader(reader, 65537))
			projectionMust(t, e)
			expected, e := os.ReadFile(filepath.Join(input, name))
			projectionMust(t, e)
			if !bytes.Equal(actual, expected) {
				t.Fatal("copied fictional input bytes differ")
			}
		}
	}
	if len(observed) != len(expectedMembers) {
		t.Fatal("copied fixture membership is incomplete")
	}
}

// projectionDocker bounds owned disposable operations; no shell or helper image is executed.
func projectionDocker(input []byte, args ...string) ([]byte, error) {
	timeout := 20 * time.Second
	if args[0] == "start" {
		timeout = 40 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	command := exec.CommandContext(ctx, "docker", args...)
	command.WaitDelay = time.Second
	command.Stdin = bytes.NewReader(input)
	output, err := command.Output()
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("Docker %s exceeded its %s deadline: %w", args[0], timeout, ctx.Err())
	}
	return output, err
}
