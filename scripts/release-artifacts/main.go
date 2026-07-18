package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/releaseartifact"
	"github.com/agentic-tooling/agentwiki/internal/releasepolicy"
)

const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

var fullGitHubSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return exitUsage
	}
	switch args[0] {
	case "matrix":
		return runMatrix(args[1:], stdout, stderr)
	case "archive-name":
		return runArchiveName(args[1:], stdout, stderr)
	case "ldflags":
		return runLDFlags(args[1:], stdout, stderr)
	case "package":
		return runPackage(args[1:], stdout, stderr)
	case "checksums":
		return runChecksums(args[1:], stdout, stderr)
	case "verify-checksums":
		return runVerifyChecksums(args[1:], stdout, stderr)
	case "verify-assets":
		return runVerifyAssets(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", args[0])
		printUsage(stderr)
		return exitUsage
	}
}

func runMatrix(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("matrix", flag.ContinueOnError)
	flags.SetOutput(stderr)
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "matrix takes no arguments")
		return exitUsage
	}
	payload := struct {
		Include []releaseartifact.Target `json:"include"`
	}{Include: releaseartifact.Targets()}
	data, err := json.Marshal(payload)
	if err != nil {
		fmt.Fprintf(stderr, "encode matrix: %v\n", err)
		return exitError
	}
	fmt.Fprintln(stdout, string(data))
	return exitOK
}

func runArchiveName(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("archive-name", flag.ContinueOnError)
	flags.SetOutput(stderr)
	version := flags.String("version", "", "strict release tag vX.Y.Z")
	targetID := flags.String("target", "", "target id")
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 0 || *version == "" || *targetID == "" {
		fmt.Fprintln(stderr, "usage: release-artifacts archive-name --version vX.Y.Z --target os-arch")
		return exitUsage
	}
	target, err := releaseartifact.TargetByID(*targetID)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	name, err := releaseartifact.ArchiveName(*version, target)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	fmt.Fprintln(stdout, name)
	return exitOK
}

func runLDFlags(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("ldflags", flag.ContinueOnError)
	flags.SetOutput(stderr)
	version := flags.String("version", "", "strict release tag vX.Y.Z")
	revision := flags.String("revision", "", "full VCS revision")
	buildTime := flags.String("build-time", "", "deterministic RFC3339 build time")
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	versionSet := flagWasSet(flags, "version")
	revisionSet := flagWasSet(flags, "revision")
	buildTimeSet := flagWasSet(flags, "build-time")
	if flags.NArg() != 0 || !versionSet || !revisionSet || !buildTimeSet {
		fmt.Fprintln(stderr, "usage: release-artifacts ldflags --version vX.Y.Z --revision REV --build-time RFC3339")
		return exitUsage
	}
	parsedVersion, err := releasepolicy.ParseTag(*version)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	revisionValue := *revision
	if !fullGitHubSHA.MatchString(revisionValue) {
		fmt.Fprintln(stderr, "revision must be the full 40-character lowercase hex GitHub source revision")
		return exitError
	}
	if _, err := parseSourceTime(*buildTime); err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "-X github.com/agentic-tooling/agentwiki/internal/buildinfo.Version=%s -X github.com/agentic-tooling/agentwiki/internal/buildinfo.Commit=%s -X github.com/agentic-tooling/agentwiki/internal/buildinfo.BuildTime=%s\n", releasepolicy.FormatTag(parsedVersion), revisionValue, strings.TrimSpace(*buildTime))
	return exitOK
}

func runPackage(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("package", flag.ContinueOnError)
	flags.SetOutput(stderr)
	version := flags.String("version", "", "strict release tag vX.Y.Z")
	targetID := flags.String("target", "", "target id")
	binary := flags.String("binary", "", "built agentwiki binary path")
	license := flags.String("license", "LICENSE", "LICENSE path")
	install := flags.String("install", "INSTALL.md", "INSTALL.md path")
	outDir := flags.String("out", "dist", "archive output directory")
	sourceDate := flags.String("source-date", "", "deterministic RFC3339 source timestamp")
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 0 || *version == "" || *targetID == "" || *binary == "" || *sourceDate == "" {
		fmt.Fprintln(stderr, "usage: release-artifacts package --version vX.Y.Z --target os-arch --binary PATH --source-date RFC3339 [--license LICENSE] [--install INSTALL.md] [--out DIR]")
		return exitUsage
	}
	sourceTime, err := parseSourceTime(*sourceDate)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	archivePath, err := releaseartifact.Package(releaseartifact.PackageOptions{
		VersionTag:  *version,
		TargetID:    *targetID,
		BinaryPath:  *binary,
		LicensePath: *license,
		InstallPath: *install,
		OutDir:      *outDir,
		SourceTime:  sourceTime,
	})
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	fmt.Fprintln(stdout, archivePath)
	return exitOK
}

func runChecksums(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("checksums", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dir := flags.String("dir", "dist", "directory containing archives")
	installer := flags.String("installer", "", "install.sh asset path to include")
	out := flags.String("out", filepath.Join("dist", releaseartifact.ChecksumFileName), "checksum manifest path")
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "checksums takes no positional arguments")
		return exitUsage
	}
	paths, err := releaseartifact.ReleaseAssetPaths(*dir, *installer)
	if err != nil {
		fmt.Fprintf(stderr, "find release assets: %v\n", err)
		return exitError
	}
	if len(paths) == 0 {
		fmt.Fprintf(stderr, "no release assets found in %s\n", *dir)
		return exitError
	}
	manifest, err := releaseartifact.ChecksumManifest(paths)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	if err := os.WriteFile(*out, manifest, 0o644); err != nil {
		fmt.Fprintf(stderr, "write checksum manifest: %v\n", err)
		return exitError
	}
	fmt.Fprintln(stdout, *out)
	return exitOK
}

func runVerifyChecksums(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("verify-checksums", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dir := flags.String("dir", "dist", "directory containing archives")
	manifestPath := flags.String("checksums", filepath.Join("dist", releaseartifact.ChecksumFileName), "checksum manifest path")
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "verify-checksums takes no positional arguments")
		return exitUsage
	}
	manifest, err := os.ReadFile(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "read checksum manifest: %v\n", err)
		return exitError
	}
	if err := releaseartifact.VerifyChecksumManifest(manifest, *dir); err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	fmt.Fprintln(stdout, "verified")
	return exitOK
}

func runVerifyAssets(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("verify-assets", flag.ContinueOnError)
	flags.SetOutput(stderr)
	version := flags.String("version", "", "strict release tag vX.Y.Z")
	dir := flags.String("dir", "dist", "directory containing release assets")
	manifestPath := flags.String("checksums", filepath.Join("dist", releaseartifact.ChecksumFileName), "checksum manifest path")
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 0 || *version == "" {
		fmt.Fprintln(stderr, "usage: release-artifacts verify-assets --version vX.Y.Z [--dir DIR] [--checksums SHA256SUMS]")
		return exitUsage
	}
	if err := releaseartifact.VerifyReleaseAssetSet(*dir, *version, *manifestPath); err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return exitError
	}
	fmt.Fprintln(stdout, "verified assets")
	return exitOK
}

func parseSourceTime(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, fmt.Errorf("source timestamp is required")
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("source timestamp %q must be RFC3339", value)
	}
	return parsed.UTC(), nil
}

func flagWasSet(flags *flag.FlagSet, name string) bool {
	wasSet := false
	flags.Visit(func(flag *flag.Flag) {
		if flag.Name == name {
			wasSet = true
		}
	})
	return wasSet
}

func printUsage(stderr io.Writer) {
	fmt.Fprintln(stderr, "usage: release-artifacts matrix")
	fmt.Fprintln(stderr, "       release-artifacts archive-name --version vX.Y.Z --target os-arch")
	fmt.Fprintln(stderr, "       release-artifacts ldflags --version vX.Y.Z --revision REV --build-time RFC3339")
	fmt.Fprintln(stderr, "       release-artifacts package --version vX.Y.Z --target os-arch --binary PATH --source-date RFC3339 [--out DIR]")
	fmt.Fprintln(stderr, "       release-artifacts checksums [--dir DIR] [--installer install.sh] [--out SHA256SUMS]")
	fmt.Fprintln(stderr, "       release-artifacts verify-checksums [--dir DIR] [--checksums SHA256SUMS]")
	fmt.Fprintln(stderr, "       release-artifacts verify-assets --version vX.Y.Z [--dir DIR] [--checksums SHA256SUMS]")
}
