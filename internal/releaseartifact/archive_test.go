package releaseartifact

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTargets_UniqueAndExpectedNativeRunners(t *testing.T) {
	targets := Targets()
	if len(targets) != 5 {
		t.Fatalf("Targets() length = %d, want 5", len(targets))
	}
	seen := map[string]Target{}
	for _, target := range targets {
		if _, ok := seen[target.ID]; ok {
			t.Fatalf("duplicate target id %q", target.ID)
		}
		seen[target.ID] = target
		if gotID := target.GOOS + "-" + target.GOARCH; gotID != target.ID {
			t.Fatalf("target %q GOOS/GOARCH = %s/%s", target.ID, target.GOOS, target.GOARCH)
		}
	}
	expected := map[string]string{
		"linux-amd64":   "ubuntu-24.04",
		"linux-arm64":   "ubuntu-24.04-arm",
		"darwin-amd64":  "macos-15-intel",
		"darwin-arm64":  "macos-15",
		"windows-amd64": "windows-2025",
	}
	for id, runner := range expected {
		target, ok := seen[id]
		if !ok {
			t.Fatalf("missing target %q", id)
		}
		if target.Runner != runner {
			t.Fatalf("target %q runner = %q, want %q", id, target.Runner, runner)
		}
	}
}

func TestArchiveName(t *testing.T) {
	for _, target := range Targets() {
		name, err := ArchiveName("v0.0.1", target)
		if err != nil {
			t.Fatalf("ArchiveName(%s) error = %v", target.ID, err)
		}
		wantSuffix := ".tar.gz"
		if target.GOOS == "windows" {
			wantSuffix = ".zip"
		}
		want := "agentwiki-v0.0.1-" + target.ID + wantSuffix
		if name != want {
			t.Fatalf("ArchiveName(%s) = %q, want %q", target.ID, name, want)
		}
	}
	if _, err := ArchiveName("0.0.1", Targets()[0]); err == nil {
		t.Fatalf("ArchiveName accepted malformed tag")
	}
}

func TestPackage_TarGzContentsAndDeterminism(t *testing.T) {
	fixture := newPackageFixture(t)
	sourceTime := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	first := packageForTest(t, fixture, "linux-amd64", filepath.Join(t.TempDir(), "first"), sourceTime)
	second := packageForTest(t, fixture, "linux-amd64", filepath.Join(t.TempDir(), "second"), sourceTime)

	assertSameFileBytes(t, first, second)
	entries := readTarGzEntries(t, first)
	want := []archiveEntryInfo{
		{Name: "agentwiki", Mode: 0o755, ModTime: sourceTime},
		{Name: "INSTALL.md", Mode: 0o644, ModTime: sourceTime},
		{Name: "LICENSE", Mode: 0o644, ModTime: sourceTime},
	}
	assertArchiveEntries(t, entries, want)
}

func TestPackage_ZipContentsAndDeterminism(t *testing.T) {
	fixture := newPackageFixture(t)
	sourceTime := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	first := packageForTest(t, fixture, "windows-amd64", filepath.Join(t.TempDir(), "first"), sourceTime)
	second := packageForTest(t, fixture, "windows-amd64", filepath.Join(t.TempDir(), "second"), sourceTime)

	assertSameFileBytes(t, first, second)
	entries := readZipEntries(t, first)
	want := []archiveEntryInfo{
		{Name: "agentwiki.exe", Mode: 0o755, ModTime: sourceTime},
		{Name: "INSTALL.md", Mode: 0o644, ModTime: sourceTime},
		{Name: "LICENSE", Mode: 0o644, ModTime: sourceTime},
	}
	assertArchiveEntries(t, entries, want)
}

func TestPackage_RejectsUnsafeOrMissingInputs(t *testing.T) {
	fixture := newPackageFixture(t)
	_, err := Package(PackageOptions{
		VersionTag:  "v0.0.1",
		TargetID:    "linux-amd64",
		BinaryPath:  fixture.binary,
		LicensePath: fixture.license,
		InstallPath: "",
		OutDir:      t.TempDir(),
		SourceTime:  time.Now(),
	})
	if err == nil {
		t.Fatalf("Package succeeded with missing INSTALL.md path")
	}
	_, err = Package(PackageOptions{
		VersionTag:  "v0.0.1",
		TargetID:    "plan9-amd64",
		BinaryPath:  fixture.binary,
		LicensePath: fixture.license,
		InstallPath: fixture.install,
		OutDir:      t.TempDir(),
		SourceTime:  time.Now(),
	})
	if err == nil {
		t.Fatalf("Package succeeded with unsupported target")
	}
}

func TestChecksumManifest_SortedVerificationAndFailure(t *testing.T) {
	fixture := newPackageFixture(t)
	dir := t.TempDir()
	sourceTime := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	linux := packageForTest(t, fixture, "linux-amd64", dir, sourceTime)
	darwin := packageForTest(t, fixture, "darwin-arm64", dir, sourceTime)
	installer := filepath.Join(dir, InstallerFileName)
	if err := os.WriteFile(installer, []byte("installer\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	manifest, err := ChecksumManifest([]string{linux, installer, darwin})
	if err != nil {
		t.Fatalf("ChecksumManifest() error = %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(manifest)), "\n")
	if len(lines) != 3 {
		t.Fatalf("manifest lines = %d, want 3:\n%s", len(lines), manifest)
	}
	if !strings.HasSuffix(lines[0], "  agentwiki-v0.0.1-darwin-arm64.tar.gz") || !strings.HasSuffix(lines[1], "  agentwiki-v0.0.1-linux-amd64.tar.gz") || !strings.HasSuffix(lines[2], "  install.sh") {
		t.Fatalf("manifest not sorted by plain filename:\n%s", manifest)
	}
	if err := VerifyChecksumManifest(manifest, dir); err != nil {
		t.Fatalf("VerifyChecksumManifest() error = %v", err)
	}
	if err := os.WriteFile(linux, []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyChecksumManifest(manifest, dir); err == nil {
		t.Fatalf("VerifyChecksumManifest succeeded after tampering")
	}
}

func TestChecksumManifest_RejectsUnsafeAndDuplicateNames(t *testing.T) {
	fixture := newPackageFixture(t)
	firstDir := t.TempDir()
	secondDir := t.TempDir()
	first := packageForTest(t, fixture, "linux-amd64", firstDir, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	second := packageForTest(t, fixture, "linux-amd64", secondDir, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if _, err := ChecksumManifest([]string{first, second}); err == nil {
		t.Fatalf("ChecksumManifest accepted duplicate plain filenames")
	}
	checksums := filepath.Join(firstDir, ChecksumFileName)
	if err := os.WriteFile(checksums, []byte("not an archive"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ChecksumManifest([]string{checksums}); err == nil {
		t.Fatalf("ChecksumManifest accepted checksum manifest as an archive")
	}
	if err := VerifyChecksumManifest([]byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa  ../agentwiki-v0.0.1-linux-amd64.tar.gz\n"), firstDir); err == nil {
		t.Fatalf("VerifyChecksumManifest accepted unsafe filename")
	}
}

func TestReleaseAssetPaths_StrictArchivesPlusInstaller(t *testing.T) {
	fixture := newPackageFixture(t)
	dir := t.TempDir()
	archive := packageForTest(t, fixture, "linux-amd64", dir, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	installer := filepath.Join(dir, InstallerFileName)
	if err := os.WriteFile(installer, []byte("installer\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "not-an-archive.txt"), []byte("ignore\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agentwiki-v0.0.1-plan9-amd64.tar.gz"), []byte("ignore\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ReleaseAssetPaths(dir, installer)
	if err != nil {
		t.Fatalf("ReleaseAssetPaths() error = %v", err)
	}
	if len(got) != 2 || filepath.Base(got[0]) != filepath.Base(archive) || filepath.Base(got[1]) != InstallerFileName {
		t.Fatalf("ReleaseAssetPaths() = %#v, want archive plus install.sh", got)
	}
	badInstaller := filepath.Join(dir, "agentwiki-installer.sh")
	if err := os.WriteFile(badInstaller, []byte("installer\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ReleaseAssetPaths(dir, badInstaller); err == nil {
		t.Fatalf("ReleaseAssetPaths accepted installer without stable install.sh filename")
	}
	if _, err := ChecksumManifest([]string{filepath.Join(dir, "agentwiki-v0.0.1-plan9-amd64.tar.gz")}); err == nil {
		t.Fatalf("ChecksumManifest accepted unsupported archive target")
	}
}

func TestVerifyReleaseAssetSet_RequiresExactAssetsAndChecksums(t *testing.T) {
	dir := t.TempDir()
	createExpectedReleaseAssets(t, dir, "v0.0.1")
	manifest, err := ChecksumManifest(pathsForManifest(t, dir, "v0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	checksums := filepath.Join(dir, ChecksumFileName)
	if err := os.WriteFile(checksums, manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyReleaseAssetSet(dir, "v0.0.1", checksums); err != nil {
		t.Fatalf("VerifyReleaseAssetSet() error = %v", err)
	}

	if err := os.Remove(filepath.Join(dir, "agentwiki-v0.0.1-linux-arm64.tar.gz")); err != nil {
		t.Fatal(err)
	}
	if err := VerifyReleaseAssetSet(dir, "v0.0.1", checksums); err == nil {
		t.Fatalf("VerifyReleaseAssetSet succeeded with missing archive")
	}
}

func TestVerifyReleaseAssetSet_RejectsExtraAssetsAndManifestMismatch(t *testing.T) {
	dir := t.TempDir()
	createExpectedReleaseAssets(t, dir, "v0.0.1")
	manifest, err := ChecksumManifest(pathsForManifest(t, dir, "v0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	checksums := filepath.Join(dir, ChecksumFileName)
	if err := os.WriteFile(checksums, manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "extra.txt"), []byte("extra\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyReleaseAssetSet(dir, "v0.0.1", checksums); err == nil {
		t.Fatalf("VerifyReleaseAssetSet accepted extra file")
	}

	if err := os.Remove(filepath.Join(dir, "extra.txt")); err != nil {
		t.Fatal(err)
	}
	manifest = []byte(strings.Replace(string(manifest), "  install.sh\n", "\n", 1))
	if err := os.WriteFile(checksums, manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyReleaseAssetSet(dir, "v0.0.1", checksums); err == nil {
		t.Fatalf("VerifyReleaseAssetSet accepted manifest missing install.sh")
	}
}

type packageFixture struct {
	binary  string
	license string
	install string
}

func createExpectedReleaseAssets(t *testing.T, dir, versionTag string) {
	t.Helper()
	for _, target := range Targets() {
		name, err := ArchiveName(versionTag, target)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, InstallerFileName), []byte("installer\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func pathsForManifest(t *testing.T, dir, versionTag string) []string {
	t.Helper()
	var paths []string
	for _, target := range Targets() {
		name, err := ArchiveName(versionTag, target)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, filepath.Join(dir, name))
	}
	paths = append(paths, filepath.Join(dir, InstallerFileName))
	return paths
}

type archiveEntryInfo struct {
	Name    string
	Mode    os.FileMode
	ModTime time.Time
}

func newPackageFixture(t *testing.T) packageFixture {
	t.Helper()
	dir := t.TempDir()
	fixture := packageFixture{
		binary:  filepath.Join(dir, "agentwiki"),
		license: filepath.Join(dir, "LICENSE"),
		install: filepath.Join(dir, "INSTALL.md"),
	}
	for path, content := range map[string]string{
		fixture.binary:  "binary\n",
		fixture.license: "license\n",
		fixture.install: "install\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return fixture
}

func packageForTest(t *testing.T, fixture packageFixture, targetID, outDir string, sourceTime time.Time) string {
	t.Helper()
	archivePath, err := Package(PackageOptions{
		VersionTag:  "v0.0.1",
		TargetID:    targetID,
		BinaryPath:  fixture.binary,
		LicensePath: fixture.license,
		InstallPath: fixture.install,
		OutDir:      outDir,
		SourceTime:  sourceTime,
	})
	if err != nil {
		t.Fatalf("Package(%s) error = %v", targetID, err)
	}
	return archivePath
}

func assertSameFileBytes(t *testing.T, first, second string) {
	t.Helper()
	firstBytes, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	secondBytes, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	if string(firstBytes) != string(secondBytes) {
		t.Fatalf("archives are not deterministic: %s and %s differ", first, second)
	}
}

func readTarGzEntries(t *testing.T, path string) []archiveEntryInfo {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var entries []archiveEntryInfo
	for {
		header, err := tr.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatal(err)
		}
		entries = append(entries, archiveEntryInfo{Name: header.Name, Mode: os.FileMode(header.Mode), ModTime: header.ModTime})
	}
	return entries
}

func readZipEntries(t *testing.T, path string) []archiveEntryInfo {
	t.Helper()
	reader, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var entries []archiveEntryInfo
	for _, file := range reader.File {
		entries = append(entries, archiveEntryInfo{Name: file.Name, Mode: file.Mode().Perm(), ModTime: file.Modified.UTC()})
	}
	return entries
}

func assertArchiveEntries(t *testing.T, got, want []archiveEntryInfo) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("archive entries = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i].Name != want[i].Name {
			t.Fatalf("entry %d name = %q, want %q", i, got[i].Name, want[i].Name)
		}
		if got[i].Mode.Perm() != want[i].Mode {
			t.Fatalf("entry %s mode = %#o, want %#o", got[i].Name, got[i].Mode.Perm(), want[i].Mode)
		}
		if !got[i].ModTime.Equal(want[i].ModTime) {
			t.Fatalf("entry %s mtime = %s, want %s", got[i].Name, got[i].ModTime, want[i].ModTime)
		}
	}
}
