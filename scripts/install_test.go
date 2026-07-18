package scripts

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/releaseartifact"
)

func TestInstallScriptSyntaxAndStaticSafety(t *testing.T) {
	script := "./install.sh"
	if out, err := exec.Command("sh", "-n", script).CombinedOutput(); err != nil {
		t.Fatalf("shell syntax failed: %v\n%s", err, out)
	}
	content, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, want := range []string{
		"mktemp -d",
		"trap cleanup EXIT HUP INT TERM",
		"sha256sum",
		"shasum -a 256",
		"verify_checksum",
		"verify_tar_contents",
		"tar -tzf",
		"tar -xzf",
		"chmod 755",
		"curl -fsSL --proto '=https' --tlsv1.2",
		"wget -qO-",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("install.sh missing %q:\n%s", want, text)
		}
	}
	for _, forbidden := range []string{"sudo ", " | sh", " | bash", "eval "} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("install.sh contains forbidden content %q:\n%s", forbidden, text)
		}
	}
}

func TestInstallScriptPrintPlanMapsPlatformAndDownloadURLs(t *testing.T) {
	cmd := exec.Command("sh", "./install.sh",
		"--version", "v0.0.1",
		"--install-dir", "/tmp/agentwiki-bin",
		"--base-url", "https://example.test/releases/v0.0.1",
		"--print-plan",
	)
	cmd.Env = append(os.Environ(), "AGENTWIKI_TEST_UNAME_S=Darwin", "AGENTWIKI_TEST_UNAME_M=arm64")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("print plan failed: %v\n%s", err, out)
	}
	output := string(out)
	for _, want := range []string{
		"version=v0.0.1",
		"target=darwin-arm64",
		"archive=agentwiki-v0.0.1-darwin-arm64.tar.gz",
		"archive_url=https://example.test/releases/v0.0.1/agentwiki-v0.0.1-darwin-arm64.tar.gz",
		"checksums_url=https://example.test/releases/v0.0.1/SHA256SUMS",
		"install_dir=/tmp/agentwiki-bin",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("print plan output = %q, want %q", output, want)
		}
	}
}

func TestInstallScriptLatestResolutionUsesResolvedVersion(t *testing.T) {
	cmd := exec.Command("sh", "./install.sh", "--print-plan")
	cmd.Env = append(os.Environ(),
		"AGENTWIKI_TEST_LATEST_VERSION=v0.0.1",
		"AGENTWIKI_TEST_UNAME_S=Linux",
		"AGENTWIKI_TEST_UNAME_M=x86_64",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("latest print plan failed: %v\n%s", err, out)
	}
	output := string(out)
	for _, want := range []string{"version=v0.0.1", "target=linux-amd64", "agentwiki-v0.0.1-linux-amd64.tar.gz"} {
		if !strings.Contains(output, want) {
			t.Fatalf("latest output = %q, want %q", output, want)
		}
	}
}

func TestInstallScriptRejectsMalformedVersionAndUnsupportedPlatform(t *testing.T) {
	tests := []struct {
		name string
		args []string
		env  []string
		want string
	}{
		{
			name: "malformed version",
			args: []string{"--version", "0.0.1", "--print-plan"},
			env:  []string{"AGENTWIKI_TEST_UNAME_S=Linux", "AGENTWIKI_TEST_UNAME_M=x86_64"},
			want: "version must match vX.Y.Z",
		},
		{
			name: "unsupported platform",
			args: []string{"--version", "v0.0.1", "--print-plan"},
			env:  []string{"AGENTWIKI_TEST_UNAME_S=FreeBSD", "AGENTWIKI_TEST_UNAME_M=x86_64"},
			want: "unsupported operating system",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.Command("sh", append([]string{"./install.sh"}, tt.args...)...)
			cmd.Env = append(os.Environ(), tt.env...)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("install.sh succeeded, want failure\n%s", out)
			}
			if !strings.Contains(string(out), tt.want) {
				t.Fatalf("output = %q, want %q", out, tt.want)
			}
		})
	}
}

func TestInstallScriptInstallsVerifiedLocalArchive(t *testing.T) {
	dist := makeInstallerDist(t)
	installDir := t.TempDir()
	cmd := exec.Command("sh", "./install.sh",
		"--version", "v0.0.1",
		"--install-dir", installDir,
		"--base-url", "file://"+dist,
	)
	cmd.Env = append(os.Environ(),
		"AGENTWIKI_ALLOW_FILE_URL=1",
		"AGENTWIKI_TEST_UNAME_S=Linux",
		"AGENTWIKI_TEST_UNAME_M=x86_64",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}
	installed := filepath.Join(installDir, "agentwiki")
	content, err := os.ReadFile(installed)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "binary\n" {
		t.Fatalf("installed content = %q, want dummy binary", content)
	}
	info, err := os.Stat(installed)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("installed binary is not executable: mode %#o", info.Mode().Perm())
	}
}

func TestInstallScriptRejectsChecksumFailure(t *testing.T) {
	dist := makeInstallerDist(t)
	if err := os.WriteFile(filepath.Join(dist, releaseartifact.ChecksumFileName), []byte(strings.Repeat("0", 64)+"  agentwiki-v0.0.1-linux-amd64.tar.gz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	installDir := t.TempDir()
	cmd := exec.Command("sh", "./install.sh",
		"--version", "v0.0.1",
		"--install-dir", installDir,
		"--base-url", "file://"+dist,
	)
	cmd.Env = append(os.Environ(),
		"AGENTWIKI_ALLOW_FILE_URL=1",
		"AGENTWIKI_TEST_UNAME_S=Linux",
		"AGENTWIKI_TEST_UNAME_M=x86_64",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("install succeeded with bad checksum\n%s", out)
	}
	if !strings.Contains(string(out), "checksum mismatch") {
		t.Fatalf("output = %q, want checksum mismatch", out)
	}
	if _, err := os.Stat(filepath.Join(installDir, "agentwiki")); !os.IsNotExist(err) {
		t.Fatalf("binary installed despite checksum failure: %v", err)
	}
}

func TestInstallScriptRejectsUnexpectedArchiveContents(t *testing.T) {
	dist := t.TempDir()
	archive := filepath.Join(dist, "agentwiki-v0.0.1-linux-amd64.tar.gz")
	writeUnexpectedTarGz(t, archive)
	manifest, err := releaseartifact.ChecksumManifest([]string{archive})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, releaseartifact.ChecksumFileName), manifest, 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sh", "./install.sh",
		"--version", "v0.0.1",
		"--install-dir", t.TempDir(),
		"--base-url", "file://"+dist,
	)
	cmd.Env = append(os.Environ(),
		"AGENTWIKI_ALLOW_FILE_URL=1",
		"AGENTWIKI_TEST_UNAME_S=Linux",
		"AGENTWIKI_TEST_UNAME_M=x86_64",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("install succeeded with unexpected archive contents\n%s", out)
	}
	if !strings.Contains(string(out), "archive contains unexpected files") {
		t.Fatalf("output = %q, want unexpected archive error", out)
	}
}

func TestInstallScriptRejectsLinkArchiveBeforeExtraction(t *testing.T) {
	dist := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside-agentwiki")
	if err := os.WriteFile(outside, []byte("outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dist, "agentwiki-v0.0.1-linux-amd64.tar.gz")
	writeSymlinkTarGz(t, archive, outside)
	installer := filepath.Join(dist, releaseartifact.InstallerFileName)
	if err := os.WriteFile(installer, []byte("installer\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest, err := releaseartifact.ChecksumManifest([]string{archive, installer})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, releaseartifact.ChecksumFileName), manifest, 0o644); err != nil {
		t.Fatal(err)
	}

	installDir := t.TempDir()
	cmd := exec.Command("sh", "./install.sh",
		"--version", "v0.0.1",
		"--install-dir", installDir,
		"--base-url", "file://"+dist,
	)
	cmd.Env = append(os.Environ(),
		"AGENTWIKI_ALLOW_FILE_URL=1",
		"AGENTWIKI_TEST_UNAME_S=Linux",
		"AGENTWIKI_TEST_UNAME_M=x86_64",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("install succeeded with symlink archive\n%s", out)
	}
	if !strings.Contains(string(out), "not a regular file") && !strings.Contains(string(out), "unexpected file") {
		t.Fatalf("output = %q, want non-regular archive rejection", out)
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "outside\n" {
		t.Fatalf("outside path changed or unreadable: content=%q err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(installDir, "agentwiki")); !os.IsNotExist(err) {
		t.Fatalf("binary installed despite symlink archive rejection: %v", err)
	}
}

func makeInstallerDist(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	binary := filepath.Join(dir, "agentwiki")
	license := filepath.Join(dir, "LICENSE")
	install := filepath.Join(dir, "INSTALL.md")
	for path, content := range map[string]string{
		binary:  "binary\n",
		license: "license\n",
		install: "install\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dist := filepath.Join(dir, "dist")
	archive, err := releaseartifact.Package(releaseartifact.PackageOptions{
		VersionTag:  "v0.0.1",
		TargetID:    "linux-amd64",
		BinaryPath:  binary,
		LicensePath: license,
		InstallPath: install,
		OutDir:      dist,
		SourceTime:  time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	installer := filepath.Join(dist, releaseartifact.InstallerFileName)
	if err := os.WriteFile(installer, []byte("installer\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest, err := releaseartifact.ChecksumManifest([]string{archive, installer})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, releaseartifact.ChecksumFileName), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	return dist
}

func writeUnexpectedTarGz(t *testing.T, path string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz := gzip.NewWriter(file)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()
	for name, content := range map[string]string{
		"agentwiki": "binary\n",
		"extra":     "unexpected\n",
	} {
		header := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
}

func writeSymlinkTarGz(t *testing.T, path, linkTarget string) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz := gzip.NewWriter(file)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()
	entries := []struct {
		name    string
		content string
	}{
		{name: "INSTALL.md", content: "install\n"},
		{name: "LICENSE", content: "license\n"},
	}
	for _, entry := range entries {
		header := &tar.Header{Name: entry.name, Mode: 0o644, Size: int64(len(entry.content)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(entry.content)); err != nil {
			t.Fatal(err)
		}
	}
	header := &tar.Header{Name: "agentwiki", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: linkTarget}
	if err := tw.WriteHeader(header); err != nil {
		t.Fatal(err)
	}
}
