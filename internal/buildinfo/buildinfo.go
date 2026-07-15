package buildinfo

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// These variables are intentionally package-level so release builds can set
// them with -ldflags -X without depending on repository state at runtime.
var (
	Version   = "dev"
	Commit    = ""
	BuildTime = ""
)

type Info struct {
	Version   string
	Commit    string
	BuildTime string
	GoVersion string
	OS        string
	Arch      string
	Dirty     bool
}

func Resolve() Info {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		info = nil
	}
	return FromBuildInfo(Version, Commit, BuildTime, info)
}

func FromBuildInfo(versionOverride, commitOverride, buildTimeOverride string, build *debug.BuildInfo) Info {
	info := Info{
		Version:   resolveVersion(versionOverride, build),
		Commit:    strings.TrimSpace(commitOverride),
		BuildTime: strings.TrimSpace(buildTimeOverride),
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
	}
	if build == nil {
		return info
	}
	if build.GoVersion != "" {
		info.GoVersion = build.GoVersion
	}
	settings := buildSettings(build.Settings)
	if info.Commit == "" {
		info.Commit = settings["vcs.revision"]
	}
	if info.BuildTime == "" {
		info.BuildTime = settings["vcs.time"]
	}
	info.Dirty = settings["vcs.modified"] == "true"
	return info
}

func resolveVersion(override string, build *debug.BuildInfo) string {
	override = strings.TrimSpace(override)
	if override != "" && override != "dev" {
		return normalizeReleaseOverride(override)
	}
	if build == nil {
		return "dev"
	}
	moduleVersion := strings.TrimSpace(build.Main.Version)
	if moduleVersion != "" && moduleVersion != "(devel)" && !looksLikePseudoVersion(moduleVersion) {
		return moduleVersion
	}
	if version := devVersion(build.Settings); version != "" {
		return version
	}
	if moduleVersion != "" && moduleVersion != "(devel)" {
		return moduleVersion
	}
	return "dev"
}

func normalizeReleaseOverride(value string) string {
	if strings.HasPrefix(value, "v") && looksLikeSemver(value[1:]) {
		return value[1:]
	}
	return value
}

func looksLikeSemver(value string) bool {
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

func looksLikePseudoVersion(value string) bool {
	value, _, _ = strings.Cut(value, "+")
	parts := strings.Split(value, "-")
	if len(parts) < 3 {
		return false
	}
	timestamp := parts[len(parts)-2]
	revision := parts[len(parts)-1]
	if len(timestamp) != 14 || revision == "" || !isHex(revision) {
		return false
	}
	for _, r := range timestamp {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func devVersion(settings []debug.BuildSetting) string {
	values := buildSettings(settings)
	revision := strings.TrimSpace(values["vcs.revision"])
	if revision == "" || !isHex(revision) {
		return ""
	}
	if len(revision) > 12 {
		revision = revision[:12]
	}
	version := "devel-" + revision
	if values["vcs.modified"] == "true" {
		version += "+dirty"
	}
	return version
}

func buildSettings(settings []debug.BuildSetting) map[string]string {
	values := make(map[string]string, len(settings))
	for _, setting := range settings {
		values[setting.Key] = setting.Value
	}
	return values
}

func isHex(value string) bool {
	for _, r := range value {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			continue
		}
		return false
	}
	return true
}

func (info Info) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "agentwiki %s\n", info.Version)
	if info.Commit != "" {
		fmt.Fprintf(&b, "  commit:  %s\n", info.Commit)
	}
	if info.BuildTime != "" {
		fmt.Fprintf(&b, "  built:   %s\n", info.BuildTime)
	}
	if info.Dirty {
		b.WriteString("  dirty:   true\n")
	}
	fmt.Fprintf(&b, "  go:      %s\n", info.GoVersion)
	fmt.Fprintf(&b, "  os/arch: %s/%s\n", info.OS, info.Arch)
	return b.String()
}
