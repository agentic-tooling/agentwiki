package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunValidateSubject_ReadsSubjectFromStdin(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"validate-subject", "--pr-title"}, strings.NewReader("feat(release): add policy\n"), &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("run() exit = %d, want %d; stderr=%q", code, exitOK, stderr.String())
	}
	if stdout.String() != "valid\n" {
		t.Fatalf("stdout = %q, want valid", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestRunValidateSubject_RejectsMergePRTitle(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"validate-subject", "--pr-title"}, strings.NewReader("Merge pull request #1 from owner/branch\n"), &stdout, &stderr)
	if code != exitError {
		t.Fatalf("run() exit = %d, want %d", code, exitError)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
	if got := stderr.String(); !strings.Contains(got, "Conventional Commit") || !strings.Contains(got, "merge subject") {
		t.Fatalf("stderr = %q, want actionable merge subject error", got)
	}
}

func TestRunNextVersion_ReadsSubjectsFromStdin(t *testing.T) {
	var stdout, stderr bytes.Buffer
	stdin := strings.NewReader("docs: only docs\nfix(api): handle subject with spaces and ; metacharacters\n")
	code := run([]string{"next-version", "--latest", "v0.1.0"}, stdin, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("run() exit = %d, want %d; stderr=%q", code, exitOK, stderr.String())
	}
	if stdout.String() != "release v0.1.1\n" {
		t.Fatalf("stdout = %q, want release v0.1.1", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestRunNextVersion_NoRelease(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"next-version", "--latest", "v0.1.0"}, strings.NewReader("docs: update docs\nci: run checks\n"), &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("run() exit = %d, want %d; stderr=%q", code, exitOK, stderr.String())
	}
	if stdout.String() != "no release\n" {
		t.Fatalf("stdout = %q, want no release", stdout.String())
	}
}

func TestRunNextVersion_GitLog_RecoversBlockedReleaseRange(t *testing.T) {
	// This is the complete non-merge log of v0.0.3..f9ab13c48150d2032f0157daf1436b1e380cd190.
	const blockedHistory = "2033b274424148d474f4c422e271f57ec189cdc2\x00fixing ignore\x00"
	const otherCommitID = "6060606060606060606060606060606060606060"
	const oldCommitID = "2033b274424148d474f4c422e271f57ec189cdc2"
	tests := []struct {
		name    string
		history string
		want    string
		wantErr string
	}{
		{
			name:    "historical commit alone produces no release",
			history: blockedHistory,
			want:    "no release\n",
		},
		{
			name:    "patch survives exemption",
			history: otherCommitID + "\x00fix(ci): handle subject with $ and ;\x00" + blockedHistory,
			want:    "release v0.0.4\n",
		},
		{
			name:    "minor survives exemption",
			history: otherCommitID + "\x00feat: add policy\x00" + blockedHistory,
			want:    "release v0.1.0\n",
		},
		{
			name:    "same subject on another commit fails",
			history: otherCommitID + "\x00fixing ignore\x00" + blockedHistory,
			wantErr: `classify subject "fixing ignore"`,
		},
		{
			name:    "same ID with another subject fails",
			history: oldCommitID + "\x00fixing something else\x00",
			wantErr: `classify subject "fixing something else"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run([]string{"next-version", "--latest", "v0.0.3", "--git-log"}, strings.NewReader(tt.history), &stdout, &stderr)
			if tt.wantErr != "" {
				if code != exitError || stdout.Len() != 0 || !strings.Contains(stderr.String(), tt.wantErr) {
					t.Fatalf("run() = (%d, %q, %q), want error containing %q", code, &stdout, &stderr, tt.wantErr)
				}
				return
			}
			if code != exitOK || stdout.String() != tt.want || stderr.Len() != 0 {
				t.Fatalf("run() = (%d, %q, %q), want success with %q", code, &stdout, &stderr, tt.want)
			}
		})
	}
}

func TestRunValidateHistory_RejectsMalformedSubjectIndependentlyOfTitle(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"validate-subject", "--pr-title"}, strings.NewReader("fix: correct policy\n"), &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("PR title rejected: %q", &stderr)
	}

	stdout.Reset()
	const history = "6050605060506050605060506050605060506050\x00fix: correct policy\x00" +
		"2033b274424148d474f4c422e271f57ec189cdc2\x00fixing ignore\x00"
	code = run([]string{"validate-history"}, strings.NewReader(history), &stdout, &stderr)
	const wantErr = `commit 2033b274424148d474f4c422e271f57ec189cdc2 subject "fixing ignore" must be a Conventional Commit subject`
	if code != exitError || stdout.Len() != 0 || !strings.Contains(stderr.String(), wantErr) {
		t.Fatalf("run() = (%d, %q, %q), want error containing %q", code, &stdout, &stderr, wantErr)
	}
}

func TestRunValidateHistory_AcceptsConventionalSubjects(t *testing.T) {
	var stdout, stderr bytes.Buffer
	const history = "6050605060506050605060506050605060506050\x00fix: correct policy\x00" +
		"6060606060606060606060606060606060606060\x00docs: keep subject with tabs\tand shell metacharacters $;&\x00"
	code := run([]string{"validate-history"}, strings.NewReader(history), &stdout, &stderr)
	if code != exitOK || stdout.String() != "valid\n" || stderr.Len() != 0 {
		t.Fatalf("run() = (%d, %q, %q), want valid history", code, &stdout, &stderr)
	}
}

func TestReadGitLog_RejectsMalformedRecords(t *testing.T) {
	const commitID = "6050605060506050605060506050605060506050"
	tests := []struct {
		name    string
		input   string
		wantErr string
	}{
		{name: "abbreviated ID", input: "6050605\x00docs: update release notes\x00", wantErr: "invalid commit ID"},
		{name: "truncated ID", input: commitID, wantErr: "read commit ID"},
		{name: "truncated subject", input: commitID + "\x00docs: update release notes", wantErr: "read subject"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commits, err := readGitLog(strings.NewReader(tt.input))
			if commits != nil || err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("readGitLog() = (%v, %v), want error containing %q", commits, err, tt.wantErr)
			}
		})
	}
}

func TestRunNextVersion_InvalidTag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"next-version", "--latest", "0.1.0"}, strings.NewReader("fix: correct policy\n"), &stdout, &stderr)
	if code != exitError {
		t.Fatalf("run() exit = %d, want %d", code, exitError)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
	if got := stderr.String(); !strings.Contains(got, "must match vX.Y.Z") {
		t.Fatalf("stderr = %q, want tag format error", got)
	}
}

func TestRunNextVersion_RejectsHugeAndOverflowingTagsBeforeReleaseOutput(t *testing.T) {
	tests := []struct {
		name      string
		latestTag string
		stdin     string
		want      string
	}{
		{
			name:      "huge tag component",
			latestTag: "v999999999999999999999999999999999999999999999999999999999999999999.0.0",
			stdin:     "fix: correct policy\n",
			want:      "major component",
		},
		{
			name:      "patch overflow",
			latestTag: "v0.0.999999999",
			stdin:     "fix: correct policy\n",
			want:      "next patch release",
		},
		{
			name:      "minor overflow",
			latestTag: "v0.999999999.0",
			stdin:     "feat: add policy\n",
			want:      "next minor release",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run([]string{"next-version", "--latest", tt.latestTag}, strings.NewReader(tt.stdin), &stdout, &stderr)
			if code != exitError {
				t.Fatalf("run() exit = %d, want %d", code, exitError)
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout = %q, want empty so invalid versions cannot be formatted as releases", stdout.String())
			}
			if got := stderr.String(); !strings.Contains(got, tt.want) {
				t.Fatalf("stderr = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRunValidateTag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"validate-tag", "v0.0.1"}, strings.NewReader(""), &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("run() exit = %d, want %d; stderr=%q", code, exitOK, stderr.String())
	}
	if stdout.String() != "valid tag v0.0.1\n" {
		t.Fatalf("stdout = %q, want valid tag", stdout.String())
	}
}
