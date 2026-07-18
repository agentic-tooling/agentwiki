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
