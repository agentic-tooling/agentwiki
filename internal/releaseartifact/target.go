package releaseartifact

import (
	"fmt"
	"runtime"

	"github.com/agentic-tooling/agentwiki/internal/releasepolicy"
)

const (
	ProductName       = "agentwiki"
	ChecksumFileName  = "SHA256SUMS"
	InstallerFileName = "install.sh"
)

type Target struct {
	ID          string `json:"target"`
	GOOS        string `json:"goos"`
	GOARCH      string `json:"goarch"`
	Runner      string `json:"runner"`
	BinaryName  string `json:"binary"`
	ArchiveExt  string `json:"archive_ext"`
	ArchiveKind string `json:"archive_kind"`
}

func Targets() []Target {
	targets := []Target{
		{ID: "linux-amd64", GOOS: "linux", GOARCH: "amd64", Runner: "ubuntu-24.04", BinaryName: ProductName, ArchiveExt: ".tar.gz", ArchiveKind: "tar.gz"},
		{ID: "linux-arm64", GOOS: "linux", GOARCH: "arm64", Runner: "ubuntu-24.04-arm", BinaryName: ProductName, ArchiveExt: ".tar.gz", ArchiveKind: "tar.gz"},
		{ID: "darwin-amd64", GOOS: "darwin", GOARCH: "amd64", Runner: "macos-15-intel", BinaryName: ProductName, ArchiveExt: ".tar.gz", ArchiveKind: "tar.gz"},
		{ID: "darwin-arm64", GOOS: "darwin", GOARCH: "arm64", Runner: "macos-15", BinaryName: ProductName, ArchiveExt: ".tar.gz", ArchiveKind: "tar.gz"},
		{ID: "windows-amd64", GOOS: "windows", GOARCH: "amd64", Runner: "windows-2025", BinaryName: ProductName + ".exe", ArchiveExt: ".zip", ArchiveKind: "zip"},
	}
	return append([]Target(nil), targets...)
}

func TargetByID(id string) (Target, error) {
	for _, target := range Targets() {
		if target.ID == id {
			return target, nil
		}
	}
	return Target{}, fmt.Errorf("unsupported target %q", id)
}

func RuntimeTarget() (Target, error) {
	return TargetFor(runtime.GOOS, runtime.GOARCH)
}

func TargetFor(goos, goarch string) (Target, error) {
	for _, target := range Targets() {
		if target.GOOS == goos && target.GOARCH == goarch {
			return target, nil
		}
	}
	return Target{}, fmt.Errorf("unsupported platform %s/%s", goos, goarch)
}

func ArchiveName(versionTag string, target Target) (string, error) {
	version, err := releasepolicy.ParseTag(versionTag)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s-%s-%s%s", ProductName, releasepolicy.FormatTag(version), target.ID, target.ArchiveExt), nil
}
