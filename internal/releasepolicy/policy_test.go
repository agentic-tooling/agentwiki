package releasepolicy

import (
	"strings"
	"testing"
)

func TestParseSubject_ValidSubjects(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want Subject
	}{
		{
			name: "type only",
			raw:  "feat: add release policy",
			want: Subject{Type: "feat", Description: "add release policy"},
		},
		{
			name: "scope",
			raw:  "fix(cli): preserve stdin subjects",
			want: Subject{Type: "fix", Scope: "cli", Description: "preserve stdin subjects"},
		},
		{
			name: "breaking with scope",
			raw:  "feat(release/api)!: change version selection",
			want: Subject{Type: "feat", Scope: "release/api", Breaking: true, Description: "change version selection"},
		},
		{
			name: "breaking without scope",
			raw:  "refactor!: simplify policy",
			want: Subject{Type: "refactor", Breaking: true, Description: "simplify policy"},
		},
		{
			name: "supported no release type",
			raw:  "docs: update release notes",
			want: Subject{Type: "docs", Description: "update release notes"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseSubject(tt.raw)
			if err != nil {
				t.Fatalf("ParseSubject() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("ParseSubject() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestParseSubject_InvalidSubjects(t *testing.T) {
	tests := []string{
		"",
		"feature: add release policy",
		"Feat: add release policy",
		"feat add release policy",
		"feat: ",
		"feat(): add release policy",
		"feat(scope with space): add release policy",
		"unknown: add release policy",
	}
	for _, raw := range tests {
		t.Run(raw, func(t *testing.T) {
			if _, err := ParseSubject(raw); err == nil {
				t.Fatalf("ParseSubject(%q) succeeded, want error", raw)
			}
		})
	}
}

func TestValidatePRTitle_RejectsMergeAndBookkeeping(t *testing.T) {
	tests := []string{
		"Merge pull request #12 from owner/branch",
		"Merge branch 'main' into release",
		"v0.0.1",
		"release: v0.0.1",
		"chore(release): v0.0.1",
	}
	for _, title := range tests {
		t.Run(title, func(t *testing.T) {
			if err := ValidatePRTitle(title); err == nil {
				t.Fatalf("ValidatePRTitle(%q) succeeded, want error", title)
			}
		})
	}
}

func TestClassifyHistorySubject_IgnoresMergeAndReleaseBookkeeping(t *testing.T) {
	tests := []string{
		"",
		"Merge pull request #12 from owner/branch",
		"Merge branch 'main'",
		"Merge remote-tracking branch 'origin/main'",
		"Merge tag 'v0.0.1'",
		"v0.0.1",
		"release: v0.0.1",
		"release v0.0.1",
		"chore(release): v0.0.1",
		"chore(release): release v0.0.1",
		"chore: release v0.0.1",
	}
	for _, raw := range tests {
		t.Run(raw, func(t *testing.T) {
			got, err := ClassifyHistorySubject(raw)
			if err != nil {
				t.Fatalf("ClassifyHistorySubject() error = %v", err)
			}
			if !got.Ignored {
				t.Fatalf("ClassifyHistorySubject(%q).Ignored = false, want true", raw)
			}
		})
	}
}

func TestClassifyHistorySubject_BumpMapping(t *testing.T) {
	tests := []struct {
		raw  string
		want Bump
	}{
		{"feat: add release policy", BumpMinor},
		{"fix: correct release policy", BumpPatch},
		{"perf: speed up release policy", BumpPatch},
		{"refactor: simplify release policy", BumpPatch},
		{"revert: remove release policy change", BumpPatch},
		{"docs!: document breaking workflow change", BumpMinor},
		{"docs: explain release policy", BumpNone},
		{"test: cover release policy", BumpNone},
		{"ci: validate release policy", BumpNone},
		{"build: compile release policy", BumpNone},
		{"style: format release policy", BumpNone},
		{"chore: maintain release policy", BumpNone},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			got, err := ClassifyHistorySubject(tt.raw)
			if err != nil {
				t.Fatalf("ClassifyHistorySubject() error = %v", err)
			}
			if got.Bump != tt.want {
				t.Fatalf("ClassifyHistorySubject().Bump = %v, want %v", got.Bump, tt.want)
			}
		})
	}
}

func TestNextVersion(t *testing.T) {
	tests := []struct {
		name      string
		latestTag string
		subjects  []string
		wantNoRel bool
		wantTag   string
		wantBump  Bump
		wantErr   bool
	}{
		{
			name:     "bootstrap first release",
			subjects: []string{"feat: add initial policy"},
			wantTag:  "v0.0.1",
			wantBump: BumpMinor,
		},
		{
			name:      "patch",
			latestTag: "v0.1.2",
			subjects:  []string{"fix: correct behavior"},
			wantTag:   "v0.1.3",
			wantBump:  BumpPatch,
		},
		{
			name:      "minor wins over patch",
			latestTag: "v0.1.2",
			subjects:  []string{"fix: correct behavior", "feat: add behavior"},
			wantTag:   "v0.2.0",
			wantBump:  BumpMinor,
		},
		{
			name:      "breaking marker maps to minor",
			latestTag: "v1.2.3",
			subjects:  []string{"docs!: change supported workflow"},
			wantTag:   "v1.3.0",
			wantBump:  BumpMinor,
		},
		{
			name:      "major tag validates but is not automatically incremented",
			latestTag: "v2.3.4",
			subjects:  []string{"feat!: change release policy"},
			wantTag:   "v2.4.0",
			wantBump:  BumpMinor,
		},
		{
			name:      "no release",
			latestTag: "v0.1.2",
			subjects:  []string{"docs: explain release policy", "test: cover release policy"},
			wantNoRel: true,
		},
		{
			name:      "ignores merge and release bookkeeping",
			latestTag: "v0.1.2",
			subjects:  []string{"Merge pull request #1 from owner/branch", "chore(release): v0.1.2", "perf: improve scan"},
			wantTag:   "v0.1.3",
			wantBump:  BumpPatch,
		},
		{
			name:      "malformed latest tag",
			latestTag: "0.1.2",
			subjects:  []string{"fix: correct behavior"},
			wantErr:   true,
		},
		{
			name:      "malformed history subject",
			latestTag: "v0.1.2",
			subjects:  []string{"fix correct behavior"},
			wantErr:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NextVersion(tt.latestTag, tt.subjects)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("NextVersion() succeeded, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("NextVersion() error = %v", err)
			}
			if got.NoRelease != tt.wantNoRel {
				t.Fatalf("NextVersion().NoRelease = %v, want %v", got.NoRelease, tt.wantNoRel)
			}
			if tt.wantNoRel {
				return
			}
			if FormatTag(got.Version) != tt.wantTag {
				t.Fatalf("NextVersion() tag = %s, want %s", FormatTag(got.Version), tt.wantTag)
			}
			if got.Bump != tt.wantBump {
				t.Fatalf("NextVersion().Bump = %v, want %v", got.Bump, tt.wantBump)
			}
		})
	}
}

func TestNextVersion_RejectsIncrementOverflow(t *testing.T) {
	tests := []struct {
		name      string
		latestTag string
		subjects  []string
		want      string
	}{
		{
			name:      "patch overflow",
			latestTag: "v0.0.999999999",
			subjects:  []string{"fix: correct behavior"},
			want:      "next patch release",
		},
		{
			name:      "minor overflow",
			latestTag: "v0.999999999.0",
			subjects:  []string{"feat: add behavior"},
			want:      "next minor release",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NextVersion(tt.latestTag, tt.subjects)
			if err == nil {
				t.Fatalf("NextVersion() succeeded, want overflow error")
			}
			if got := err.Error(); !containsAll(got, tt.want, "supported maximum") {
				t.Fatalf("NextVersion() error = %q, want actionable overflow error", got)
			}
		})
	}
}

func TestParseTag_Strict(t *testing.T) {
	valid := []string{"v0.0.1", "v1.2.3", " v10.20.30 ", "v999999999.999999999.999999999"}
	for _, raw := range valid {
		t.Run(raw, func(t *testing.T) {
			if _, err := ParseTag(raw); err != nil {
				t.Fatalf("ParseTag(%q) error = %v", raw, err)
			}
		})
	}

	invalid := []string{"", "0.0.1", "v1", "v1.2", "v01.2.3", "v1.02.3", "v1.2.03", "v1.2.3-alpha"}
	for _, raw := range invalid {
		t.Run(raw, func(t *testing.T) {
			if _, err := ParseTag(raw); err == nil {
				t.Fatalf("ParseTag(%q) succeeded, want error", raw)
			}
		})
	}
}

func TestParseTag_RejectsHugeComponents(t *testing.T) {
	tests := []struct {
		name string
		tag  string
		want string
	}{
		{
			name: "major over supported maximum",
			tag:  "v1000000000.0.0",
			want: "major component",
		},
		{
			name: "minor over supported maximum",
			tag:  "v0.1000000000.0",
			want: "minor component",
		},
		{
			name: "patch over supported maximum",
			tag:  "v0.0.1000000000",
			want: "patch component",
		},
		{
			name: "major exceeds strconv range",
			tag:  "v999999999999999999999999999999999999999999999999999999999999999999.0.0",
			want: "major component",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseTag(tt.tag)
			if err == nil {
				t.Fatalf("ParseTag(%q) succeeded, want error", tt.tag)
			}
			if got := err.Error(); !containsAll(got, tt.want, "0..999999999") && !containsAll(got, tt.want, "supported maximum 999999999") {
				t.Fatalf("ParseTag() error = %q, want component range error", got)
			}
		})
	}
}

func containsAll(value string, needles ...string) bool {
	for _, needle := range needles {
		if !strings.Contains(value, needle) {
			return false
		}
	}
	return true
}
