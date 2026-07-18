package releaseartifact

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/releasepolicy"
)

type PackageOptions struct {
	VersionTag  string
	TargetID    string
	BinaryPath  string
	LicensePath string
	InstallPath string
	OutDir      string
	SourceTime  time.Time
}

func Package(opts PackageOptions) (string, error) {
	target, err := TargetByID(opts.TargetID)
	if err != nil {
		return "", err
	}
	if opts.SourceTime.IsZero() {
		return "", errors.New("source timestamp is required")
	}
	sourceTime := opts.SourceTime.UTC()
	name, err := ArchiveName(opts.VersionTag, target)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(opts.OutDir, 0o755); err != nil {
		return "", fmt.Errorf("create output directory: %w", err)
	}
	archivePath := filepath.Join(opts.OutDir, name)
	entries := []archiveEntry{
		{Name: target.BinaryName, SourcePath: opts.BinaryPath, Mode: 0o755},
		{Name: "INSTALL.md", SourcePath: opts.InstallPath, Mode: 0o644},
		{Name: "LICENSE", SourcePath: opts.LicensePath, Mode: 0o644},
	}
	for _, entry := range entries {
		if err := validateArchiveEntry(entry); err != nil {
			return "", err
		}
	}
	switch target.ArchiveKind {
	case "tar.gz":
		err = writeTarGz(archivePath, entries, sourceTime)
	case "zip":
		err = writeZip(archivePath, entries, sourceTime)
	default:
		err = fmt.Errorf("unsupported archive kind %q", target.ArchiveKind)
	}
	if err != nil {
		_ = os.Remove(archivePath)
		return "", err
	}
	return archivePath, nil
}

func ChecksumManifest(paths []string) ([]byte, error) {
	records := make([]checksumRecord, 0, len(paths))
	seen := map[string]struct{}{}
	for _, path := range paths {
		name := filepath.Base(path)
		if !safeReleaseAssetName(name) || name == ChecksumFileName {
			return nil, fmt.Errorf("unsafe release asset filename %q", name)
		}
		if _, ok := seen[name]; ok {
			return nil, fmt.Errorf("duplicate release asset filename %q", name)
		}
		seen[name] = struct{}{}
		sum, err := sha256File(path)
		if err != nil {
			return nil, err
		}
		records = append(records, checksumRecord{Name: name, Sum: sum})
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Name < records[j].Name })

	var b strings.Builder
	for _, record := range records {
		fmt.Fprintf(&b, "%s  %s\n", record.Sum, record.Name)
	}
	return []byte(b.String()), nil
}

func VerifyChecksumManifest(manifest []byte, dir string) error {
	expected, err := parseChecksumManifest(manifest)
	if err != nil {
		return err
	}
	for _, record := range expected {
		path := filepath.Join(dir, record.Name)
		if filepath.Base(path) != record.Name {
			return fmt.Errorf("unsafe checksum filename %q", record.Name)
		}
		got, err := sha256File(path)
		if err != nil {
			return err
		}
		if got != record.Sum {
			return fmt.Errorf("checksum mismatch for %s", record.Name)
		}
	}
	return nil
}

func ExpectedReleaseAssetNames(versionTag string) ([]string, error) {
	names := make([]string, 0, len(Targets())+2)
	for _, target := range Targets() {
		name, err := ArchiveName(versionTag, target)
		if err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	names = append(names, InstallerFileName, ChecksumFileName)
	sort.Strings(names)
	return names, nil
}

func VerifyReleaseAssetSet(dir, versionTag, checksumsPath string) error {
	expected, err := ExpectedReleaseAssetNames(versionTag)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var got []string
	for _, entry := range entries {
		if entry.IsDir() {
			return fmt.Errorf("release asset directory contains unexpected directory %q", entry.Name())
		}
		name := entry.Name()
		if !safeReleaseAssetName(name) {
			return fmt.Errorf("release asset directory contains unexpected file %q", name)
		}
		got = append(got, name)
	}
	sort.Strings(got)
	if strings.Join(got, "\n") != strings.Join(expected, "\n") {
		return fmt.Errorf("release asset set mismatch: got [%s], want [%s]", strings.Join(got, ", "), strings.Join(expected, ", "))
	}
	manifest, err := os.ReadFile(checksumsPath)
	if err != nil {
		return fmt.Errorf("read checksum manifest: %w", err)
	}
	records, err := parseChecksumManifest(manifest)
	if err != nil {
		return err
	}
	wantManifestNames := make([]string, 0, len(expected)-1)
	for _, name := range expected {
		if name != ChecksumFileName {
			wantManifestNames = append(wantManifestNames, name)
		}
	}
	var gotManifestNames []string
	for _, record := range records {
		gotManifestNames = append(gotManifestNames, record.Name)
	}
	sort.Strings(gotManifestNames)
	if strings.Join(gotManifestNames, "\n") != strings.Join(wantManifestNames, "\n") {
		return fmt.Errorf("checksum manifest asset set mismatch: got [%s], want [%s]", strings.Join(gotManifestNames, ", "), strings.Join(wantManifestNames, ", "))
	}
	return VerifyChecksumManifest(manifest, dir)
}

func ReleaseAssetPaths(dir string, installerPath string) ([]string, error) {
	paths, err := FindArchives(dir)
	if err != nil {
		return nil, err
	}
	if installerPath != "" {
		if filepath.Base(installerPath) != InstallerFileName {
			return nil, fmt.Errorf("installer asset must be named %s", InstallerFileName)
		}
		paths = append(paths, installerPath)
	}
	sort.Slice(paths, func(i, j int) bool { return filepath.Base(paths[i]) < filepath.Base(paths[j]) })
	return paths, nil
}

func FindArchives(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if safeArchiveFileName(name) {
			paths = append(paths, filepath.Join(dir, name))
		}
	}
	sort.Slice(paths, func(i, j int) bool { return filepath.Base(paths[i]) < filepath.Base(paths[j]) })
	return paths, nil
}

type archiveEntry struct {
	Name       string
	SourcePath string
	Mode       os.FileMode
}

type checksumRecord struct {
	Name string
	Sum  string
}

func writeTarGz(path string, entries []archiveEntry, sourceTime time.Time) error {
	file, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create archive: %w", err)
	}
	defer file.Close()

	gz, err := gzip.NewWriterLevel(file, gzip.BestCompression)
	if err != nil {
		return fmt.Errorf("create gzip writer: %w", err)
	}
	gz.Name = ""
	gz.ModTime = sourceTime
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		if err := writeTarEntry(tw, entry, sourceTime); err != nil {
			_ = tw.Close()
			_ = gz.Close()
			return err
		}
	}
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		return fmt.Errorf("close tar archive: %w", err)
	}
	if err := gz.Close(); err != nil {
		return fmt.Errorf("close gzip archive: %w", err)
	}
	return nil
}

func writeTarEntry(tw *tar.Writer, entry archiveEntry, sourceTime time.Time) error {
	info, err := os.Stat(entry.SourcePath)
	if err != nil {
		return fmt.Errorf("stat %s: %w", entry.SourcePath, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", entry.SourcePath)
	}
	header := &tar.Header{
		Name:       entry.Name,
		Mode:       int64(entry.Mode.Perm()),
		Size:       info.Size(),
		ModTime:    sourceTime,
		AccessTime: sourceTime,
		ChangeTime: sourceTime,
		Typeflag:   tar.TypeReg,
		Format:     tar.FormatPAX,
	}
	if err := tw.WriteHeader(header); err != nil {
		return fmt.Errorf("write tar header for %s: %w", entry.Name, err)
	}
	return copyFileContents(tw, entry.SourcePath)
}

func writeZip(path string, entries []archiveEntry, sourceTime time.Time) error {
	file, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create archive: %w", err)
	}
	defer file.Close()

	zw := zip.NewWriter(file)
	for _, entry := range entries {
		if err := writeZipEntry(zw, entry, sourceTime); err != nil {
			_ = zw.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("close zip archive: %w", err)
	}
	return nil
}

func writeZipEntry(zw *zip.Writer, entry archiveEntry, sourceTime time.Time) error {
	info, err := os.Stat(entry.SourcePath)
	if err != nil {
		return fmt.Errorf("stat %s: %w", entry.SourcePath, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", entry.SourcePath)
	}
	header := &zip.FileHeader{Name: entry.Name, Method: zip.Deflate}
	header.SetModTime(sourceTime)
	header.SetMode(entry.Mode)
	writer, err := zw.CreateHeader(header)
	if err != nil {
		return fmt.Errorf("write zip header for %s: %w", entry.Name, err)
	}
	return copyFileContents(writer, entry.SourcePath)
}

func validateArchiveEntry(entry archiveEntry) error {
	if !safeArchiveEntryName(entry.Name) {
		return fmt.Errorf("unsafe archive entry name %q", entry.Name)
	}
	if entry.SourcePath == "" {
		return fmt.Errorf("source path for %s is required", entry.Name)
	}
	return nil
}

func safeArchiveEntryName(name string) bool {
	return name != "" && name == filepath.Base(name) && name != "." && name != ".." && !strings.Contains(name, "/") && !strings.Contains(name, `\`)
}

func safeArchiveFileName(name string) bool {
	if !safeArchiveEntryName(name) {
		return false
	}
	if !strings.HasPrefix(name, ProductName+"-") {
		return false
	}
	remainder := strings.TrimPrefix(name, ProductName+"-")
	for _, target := range Targets() {
		suffix := "-" + target.ID + target.ArchiveExt
		if !strings.HasSuffix(remainder, suffix) {
			continue
		}
		versionTag := strings.TrimSuffix(remainder, suffix)
		if _, err := releasepolicy.ParseTag(versionTag); err == nil {
			return true
		}
	}
	return false
}

func safeReleaseAssetName(name string) bool {
	return safeArchiveFileName(name) || name == InstallerFileName || name == ChecksumFileName
}

func copyFileContents(writer io.Writer, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer file.Close()
	if _, err := io.Copy(writer, file); err != nil {
		return fmt.Errorf("copy %s: %w", path, err)
	}
	return nil
}

func sha256File(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", path, err)
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func parseChecksumManifest(manifest []byte) ([]checksumRecord, error) {
	lines := strings.Split(string(manifest), "\n")
	records := make([]checksumRecord, 0, len(lines))
	seen := map[string]struct{}{}
	for i, line := range lines {
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) != 2 {
			return nil, fmt.Errorf("checksum line %d must contain hex digest and filename", i+1)
		}
		sum, name := parts[0], parts[1]
		if len(sum) != sha256.Size*2 || strings.ToLower(sum) != sum {
			return nil, fmt.Errorf("checksum line %d has invalid SHA-256 digest", i+1)
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return nil, fmt.Errorf("checksum line %d has invalid SHA-256 digest: %w", i+1, err)
		}
		if !safeReleaseAssetName(name) || name == ChecksumFileName {
			return nil, fmt.Errorf("checksum line %d has unsafe filename %q", i+1, name)
		}
		if _, ok := seen[name]; ok {
			return nil, fmt.Errorf("checksum line %d duplicates filename %q", i+1, name)
		}
		seen[name] = struct{}{}
		records = append(records, checksumRecord{Name: name, Sum: sum})
	}
	if len(records) == 0 {
		return nil, errors.New("checksum manifest is empty")
	}
	return records, nil
}
