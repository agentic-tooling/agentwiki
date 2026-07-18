package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentic-tooling/agentwiki/internal/releaseartifact"
)

func TestRunMatrix_EmitsAuthoritativeTargets(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"matrix"}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("run(matrix) exit = %d, stderr = %q", code, stderr.String())
	}
	var payload struct {
		Include []releaseartifact.Target `json:"include"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &payload); err != nil {
		t.Fatalf("matrix JSON invalid: %v\n%s", err, stdout.String())
	}
	if len(payload.Include) != len(releaseartifact.Targets()) {
		t.Fatalf("matrix targets = %d, want %d", len(payload.Include), len(releaseartifact.Targets()))
	}
}

func TestRunLDFlags_ValidatesAndPrintsBuildInfoOverrides(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"ldflags",
		"--version", "v0.0.1",
		"--revision", "0123456789abcdef0123456789abcdef01234567",
		"--build-time", "2026-01-02T03:04:05Z",
	}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("run(ldflags) exit = %d, stderr = %q", code, stderr.String())
	}
	got := stdout.String()
	for _, want := range []string{
		"-X github.com/agentic-tooling/agentwiki/internal/buildinfo.Version=v0.0.1",
		"-X github.com/agentic-tooling/agentwiki/internal/buildinfo.Commit=0123456789abcdef0123456789abcdef01234567",
		"-X github.com/agentic-tooling/agentwiki/internal/buildinfo.BuildTime=2026-01-02T03:04:05Z",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("ldflags output missing %q:\n%s", want, got)
		}
	}
}

func TestRunLDFlags_RejectsMalformedInputs(t *testing.T) {
	tests := [][]string{
		{"ldflags", "--version", "0.0.1", "--revision", "0123456789abcdef0123456789abcdef01234567", "--build-time", "2026-01-02T03:04:05Z"},
		{"ldflags", "--version", "v0.0.1", "--revision", "0123456789abcdef0123456789abcdef01234567", "--build-time", "not-time"},
		{"ldflags", "--version", "v0.0.1", "--revision", "", "--build-time", "2026-01-02T03:04:05Z"},
		{"ldflags", "--version", "v0.0.1", "--revision", "0123456789abcdef", "--build-time", "2026-01-02T03:04:05Z"},
		{"ldflags", "--version", "v0.0.1", "--revision", "0123456789abcdef0123456789abcdef0123456G", "--build-time", "2026-01-02T03:04:05Z"},
		{"ldflags", "--version", "v0.0.1", "--revision", "0123456789ABCDEF0123456789ABCDEF01234567", "--build-time", "2026-01-02T03:04:05Z"},
		{"ldflags", "--version", "v0.0.1", "--revision", "0123456789abcdef0123456789abcdef01234567 -X injected=value", "--build-time", "2026-01-02T03:04:05Z"},
		{"ldflags", "--version", "v0.0.1", "--revision", "0123456789abcdef0123456789abcdef01234567\n", "--build-time", "2026-01-02T03:04:05Z"},
	}
	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(args, &stdout, &stderr)
			if code != exitError {
				t.Fatalf("run() exit = %d, want %d; stderr=%q", code, exitError, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want empty", stdout.String())
			}
		})
	}
}

func TestRunPackageChecksumsAndVerify(t *testing.T) {
	fixture := newCLIFixture(t)
	dist := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"package",
		"--version", "v0.0.1",
		"--target", "linux-amd64",
		"--binary", fixture.binary,
		"--license", fixture.license,
		"--install", fixture.install,
		"--source-date", "2026-01-02T03:04:05Z",
		"--out", dist,
	}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("run(package) exit = %d, stderr = %q", code, stderr.String())
	}
	archivePath := strings.TrimSpace(stdout.String())
	if filepath.Base(archivePath) != "agentwiki-v0.0.1-linux-amd64.tar.gz" {
		t.Fatalf("archive path = %q", archivePath)
	}

	stdout.Reset()
	stderr.Reset()
	manifest := filepath.Join(dist, releaseartifact.ChecksumFileName)
	installer := filepath.Join(dist, releaseartifact.InstallerFileName)
	if err := os.WriteFile(installer, []byte("installer\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	code = run([]string{"checksums", "--dir", dist, "--installer", installer, "--out", manifest}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("run(checksums) exit = %d, stderr = %q", code, stderr.String())
	}
	manifestBytes, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(manifestBytes), "  install.sh\n") {
		t.Fatalf("manifest missing install.sh:\n%s", manifestBytes)
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"verify-checksums", "--dir", dist, "--checksums", manifest}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("run(verify-checksums) exit = %d, stderr = %q", code, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != "verified" {
		t.Fatalf("stdout = %q, want verified", stdout.String())
	}

	if err := os.WriteFile(archivePath, []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"verify-checksums", "--dir", dist, "--checksums", manifest}, &stdout, &stderr)
	if code != exitError {
		t.Fatalf("run(verify-checksums after tamper) exit = %d, want %d", code, exitError)
	}
	if !strings.Contains(stderr.String(), "checksum mismatch") {
		t.Fatalf("stderr = %q, want checksum mismatch", stderr.String())
	}
}

func TestRunVerifyAssets(t *testing.T) {
	dir := t.TempDir()
	for _, target := range releaseartifact.Targets() {
		name, err := releaseartifact.ArchiveName("v0.0.1", target)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, releaseartifact.InstallerFileName), []byte("installer\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	paths, err := releaseartifact.ReleaseAssetPaths(dir, filepath.Join(dir, releaseartifact.InstallerFileName))
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := releaseartifact.ChecksumManifest(paths)
	if err != nil {
		t.Fatal(err)
	}
	checksums := filepath.Join(dir, releaseartifact.ChecksumFileName)
	if err := os.WriteFile(checksums, manifest, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"verify-assets", "--version", "v0.0.1", "--dir", dir, "--checksums", checksums}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("run(verify-assets) exit = %d, stderr = %q", code, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != "verified assets" {
		t.Fatalf("stdout = %q, want verified assets", stdout.String())
	}

	if err := os.WriteFile(filepath.Join(dir, "extra.txt"), []byte("extra\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"verify-assets", "--version", "v0.0.1", "--dir", dir, "--checksums", checksums}, &stdout, &stderr)
	if code != exitError {
		t.Fatalf("run(verify-assets with extra) exit = %d, want %d", code, exitError)
	}
	if !strings.Contains(stderr.String(), "unexpected file") {
		t.Fatalf("stderr = %q, want unexpected file", stderr.String())
	}
}

type cliFixture struct {
	binary  string
	license string
	install string
}

func newCLIFixture(t *testing.T) cliFixture {
	t.Helper()
	dir := t.TempDir()
	fixture := cliFixture{
		binary:  filepath.Join(dir, "agentwiki"),
		license: filepath.Join(dir, "LICENSE"),
		install: filepath.Join(dir, "INSTALL.md"),
	}
	for path, content := range map[string]string{
		fixture.binary:  "binary\n",
		fixture.license: "license\n",
		fixture.install: "install\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return fixture
}
