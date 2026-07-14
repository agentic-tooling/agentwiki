package buildinfo

import (
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

func TestFromBuildInfoVersionResolution(t *testing.T) {
	tests := []struct {
		name     string
		override string
		build    *debug.BuildInfo
		want     string
	}{
		{
			name:     "release override wins and strips v prefix",
			override: "v0.0.1",
			build:    buildInfo("v9.9.9", nil),
			want:     "0.0.1",
		},
		{
			name:     "release override without v is kept",
			override: "0.0.1",
			build:    buildInfo("v9.9.9", nil),
			want:     "0.0.1",
		},
		{
			name:     "dev override is ignored",
			override: "dev",
			build:    buildInfo("v0.0.1", nil),
			want:     "v0.0.1",
		},
		{
			name:  "module install tag is recognizable",
			build: buildInfo("v0.0.1", nil),
			want:  "v0.0.1",
		},
		{
			name: "local pseudo version uses VCS dev identifier",
			build: buildInfo("v0.0.0-20260714123908-2b0eeacc09d3+dirty", []debug.BuildSetting{
				{Key: "vcs.revision", Value: "2b0eeacc09d3e38c58225f50160d93219addb987"},
				{Key: "vcs.modified", Value: "true"},
			}),
			want: "devel-2b0eeacc09d3+dirty",
		},
		{
			name: "clean dev revision",
			build: buildInfo("(devel)", []debug.BuildSetting{
				{Key: "vcs.revision", Value: "0123456789abcdef"},
				{Key: "vcs.modified", Value: "false"},
			}),
			want: "devel-0123456789ab",
		},
		{
			name: "dirty dev revision",
			build: buildInfo("(devel)", []debug.BuildSetting{
				{Key: "vcs.revision", Value: "abcdef0123456789"},
				{Key: "vcs.modified", Value: "true"},
			}),
			want: "devel-abcdef012345+dirty",
		},
		{
			name: "short revision is not padded",
			build: buildInfo("(devel)", []debug.BuildSetting{
				{Key: "vcs.revision", Value: "abc123"},
			}),
			want: "devel-abc123",
		},
		{
			name: "malformed revision falls back",
			build: buildInfo("(devel)", []debug.BuildSetting{
				{Key: "vcs.revision", Value: "not-a-sha"},
			}),
			want: "dev",
		},
		{
			name:  "missing revision falls back",
			build: buildInfo("(devel)", nil),
			want:  "dev",
		},
		{
			name:  "nil build info falls back",
			build: nil,
			want:  "dev",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FromBuildInfo(tt.override, "", "", tt.build)
			if got.Version != tt.want {
				t.Fatalf("Version = %q, want %q", got.Version, tt.want)
			}
		})
	}
}

func TestFromBuildInfoProvenance(t *testing.T) {
	info := FromBuildInfo("", "", "", &debug.BuildInfo{
		GoVersion: "go1.25.0",
		Main:      debug.Module{Version: "(devel)"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "0123456789abcdef"},
			{Key: "vcs.time", Value: "2026-07-14T12:00:00Z"},
			{Key: "vcs.modified", Value: "true"},
		},
	})
	if info.Commit != "0123456789abcdef" || info.BuildTime != "2026-07-14T12:00:00Z" || !info.Dirty {
		t.Fatalf("Info = %#v, want VCS provenance", info)
	}
	if info.GoVersion != "go1.25.0" || info.OS != runtime.GOOS || info.Arch != runtime.GOARCH {
		t.Fatalf("Info = %#v, want runtime build facts", info)
	}

	override := FromBuildInfo("0.0.1", "commit-override", "time-override", infoToBuild(info))
	if override.Commit != "commit-override" || override.BuildTime != "time-override" {
		t.Fatalf("override info = %#v, want ldflags provenance", override)
	}
}

func TestInfoStringOmitsUnavailableProvenance(t *testing.T) {
	info := Info{Version: "dev", GoVersion: "go1.25.0", OS: "linux", Arch: "amd64"}
	got := info.String()
	if strings.Contains(got, "commit:") || strings.Contains(got, "built:") || strings.Contains(got, "dirty:") {
		t.Fatalf("String() = %q, want unavailable provenance omitted", got)
	}
	for _, want := range []string{"agentwiki dev", "go:      go1.25.0", "os/arch: linux/amd64"} {
		if !strings.Contains(got, want) {
			t.Fatalf("String() = %q, want %q", got, want)
		}
	}
}

func buildInfo(version string, settings []debug.BuildSetting) *debug.BuildInfo {
	return &debug.BuildInfo{
		GoVersion: "go1.25.0",
		Main:      debug.Module{Version: version},
		Settings:  settings,
	}
}

func infoToBuild(info Info) *debug.BuildInfo {
	return &debug.BuildInfo{
		GoVersion: info.GoVersion,
		Main:      debug.Module{Version: "(devel)"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: info.Commit},
			{Key: "vcs.time", Value: info.BuildTime},
			{Key: "vcs.modified", Value: "true"},
		},
	}
}
