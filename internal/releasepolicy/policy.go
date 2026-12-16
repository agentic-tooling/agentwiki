package releasepolicy

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	subjectRE          = regexp.MustCompile(`^([a-z]+)(?:\(([A-Za-z0-9][A-Za-z0-9._/-]{0,63})\))?(!)?: (.+)$`)
	tagRE              = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	errBreakingSubject = errors.New("major releases are disabled; remove the ! marker")
)

// MaxVersionComponent keeps release decisions identical on 32-bit and 64-bit runners.
const MaxVersionComponent = 999_999_999

var supportedTypes = map[string]struct{}{
	"build":    {},
	"chore":    {},
	"ci":       {},
	"docs":     {},
	"feat":     {},
	"fix":      {},
	"perf":     {},
	"refactor": {},
	"revert":   {},
	"style":    {},
	"test":     {},
}

type Subject struct {
	Type        string
	Scope       string
	Description string
}

type Version struct {
	Major int
	Minor int
	Patch int
}

type Bump int

const (
	BumpNone Bump = iota
	BumpPatch
	BumpMinor
)

type Classification struct {
	Subject Subject
	Ignored bool
	Bump    Bump
}

type NextVersionResult struct {
	NoRelease bool
	Version   Version
	Bump      Bump
}

func ParseSubject(raw string) (Subject, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Subject{}, errors.New("subject is required")
	}
	match := subjectRE.FindStringSubmatch(raw)
	if match == nil {
		return Subject{}, errors.New("subject must match type(scope): description or type: description")
	}
	if match[3] != "" {
		return Subject{}, errBreakingSubject
	}
	typ := match[1]
	if _, ok := supportedTypes[typ]; !ok {
		return Subject{}, fmt.Errorf("unsupported conventional commit type %q", typ)
	}
	description := strings.TrimSpace(match[4])
	if description == "" {
		return Subject{}, errors.New("description is required")
	}
	return Subject{Type: typ, Scope: match[2], Description: description}, nil
}

// ValidateBreakingMarkers checks every message line for breaking headers and footers,
// including messages whose subjects are exempt from Conventional Commit validation.
func ValidateBreakingMarkers(message string) error {
	for line := range strings.SplitSeq(message, "\n") {
		if _, err := ParseSubject(line); errors.Is(err, errBreakingSubject) {
			return err
		}
		line = strings.ToUpper(strings.TrimSpace(line))
		if strings.HasPrefix(line, "BREAKING CHANGE:") || strings.HasPrefix(line, "BREAKING-CHANGE:") {
			return errors.New("major releases are disabled; remove the BREAKING CHANGE footer")
		}
	}
	return nil
}

func ValidatePRTitle(title string) error {
	title = strings.TrimSpace(title)
	if isMergeSubject(title) {
		return fmt.Errorf("PR title must be a Conventional Commit subject, not a merge subject")
	}
	if isReleaseBookkeeping(title) {
		return fmt.Errorf("PR title must describe the change, not release bookkeeping")
	}
	if _, err := ParseSubject(title); err != nil {
		return fmt.Errorf("PR title must be a Conventional Commit subject: %w", err)
	}
	return nil
}

func ClassifyHistorySubject(raw string) (Classification, error) {
	if err := ValidateBreakingMarkers(raw); err != nil {
		return Classification{}, err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" || isMergeSubject(raw) || isReleaseBookkeeping(raw) {
		return Classification{Ignored: true}, nil
	}
	subject, err := ParseSubject(raw)
	if err != nil {
		return Classification{}, err
	}
	return Classification{Subject: subject, Bump: bumpForSubject(subject)}, nil
}

func NextVersion(latestTag string, subjects []string) (NextVersionResult, error) {
	var latest Version
	haveLatest := latestTag != ""
	if haveLatest {
		parsed, err := ParseReleaseTag(latestTag)
		if err != nil {
			return NextVersionResult{}, err
		}
		latest = parsed
	}

	bump := BumpNone
	for _, raw := range subjects {
		classification, err := ClassifyHistorySubject(raw)
		if err != nil {
			return NextVersionResult{}, fmt.Errorf("classify subject %q: %w", raw, err)
		}
		if classification.Ignored {
			continue
		}
		if classification.Bump > bump {
			bump = classification.Bump
		}
	}
	if bump == BumpNone {
		return NextVersionResult{NoRelease: true}, nil
	}
	if !haveLatest {
		return NextVersionResult{Version: Version{Major: 0, Minor: 0, Patch: 1}, Bump: bump}, nil
	}
	next := latest
	switch bump {
	case BumpMinor:
		if next.Minor == MaxVersionComponent {
			return NextVersionResult{}, fmt.Errorf("cannot calculate next minor release from %s: minor component is already at supported maximum %d", FormatTag(latest), MaxVersionComponent)
		}
		next.Minor++
		next.Patch = 0
	case BumpPatch:
		if next.Patch == MaxVersionComponent {
			return NextVersionResult{}, fmt.Errorf("cannot calculate next patch release from %s: patch component is already at supported maximum %d", FormatTag(latest), MaxVersionComponent)
		}
		next.Patch++
	}
	return NextVersionResult{Version: next, Bump: bump}, nil
}

func ParseTag(raw string) (Version, error) {
	raw = strings.TrimSpace(raw)
	match := tagRE.FindStringSubmatch(raw)
	if match == nil {
		return Version{}, fmt.Errorf("tag %q must match vX.Y.Z", raw)
	}
	major, err := parseVersionComponent("major", match[1])
	if err != nil {
		return Version{}, fmt.Errorf("tag %q is invalid: %w", raw, err)
	}
	minor, err := parseVersionComponent("minor", match[2])
	if err != nil {
		return Version{}, fmt.Errorf("tag %q is invalid: %w", raw, err)
	}
	patch, err := parseVersionComponent("patch", match[3])
	if err != nil {
		return Version{}, fmt.Errorf("tag %q is invalid: %w", raw, err)
	}
	return Version{Major: major, Minor: minor, Patch: patch}, nil
}

// ParseReleaseTag accepts only exact v0 tags for the automated release workflow.
func ParseReleaseTag(raw string) (Version, error) {
	if strings.TrimSpace(raw) != raw {
		return Version{}, fmt.Errorf("tag %q must match vX.Y.Z without surrounding whitespace", raw)
	}
	version, err := ParseTag(raw)
	if err != nil {
		return Version{}, err
	}
	if version.Major != 0 {
		return Version{}, fmt.Errorf("tag %q: major releases are disabled; only v0.Y.Z is allowed", raw)
	}
	return version, nil
}

func FormatTag(version Version) string {
	return fmt.Sprintf("v%d.%d.%d", version.Major, version.Minor, version.Patch)
}

func parseVersionComponent(name, raw string) (int, error) {
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s component %q must be a base-10 integer in range 0..%d", name, raw, MaxVersionComponent)
	}
	if value > MaxVersionComponent {
		return 0, fmt.Errorf("%s component %q exceeds supported maximum %d", name, raw, MaxVersionComponent)
	}
	return int(value), nil
}

func bumpForSubject(subject Subject) Bump {
	switch subject.Type {
	case "feat":
		return BumpMinor
	case "fix", "perf", "refactor", "revert":
		return BumpPatch
	default:
		return BumpNone
	}
}

func isMergeSubject(subject string) bool {
	subject = strings.TrimSpace(subject)
	for _, prefix := range []string{
		"Merge pull request #",
		"Merge branch ",
		"Merge remote-tracking branch ",
		"Merge tag ",
	} {
		if strings.HasPrefix(subject, prefix) {
			return true
		}
	}
	return false
}

func isReleaseBookkeeping(subject string) bool {
	subject = strings.TrimSpace(subject)
	if _, err := ParseTag(subject); err == nil {
		return true
	}
	lower := strings.ToLower(subject)
	if strings.HasPrefix(lower, "release: ") || strings.HasPrefix(lower, "release ") {
		return containsStrictTag(subject)
	}
	parsed, err := ParseSubject(subject)
	if err != nil {
		return false
	}
	if parsed.Scope == "release" && (isTagText(parsed.Description) || isReleaseTagText(parsed.Description)) {
		return true
	}
	return parsed.Scope == "" && isReleaseTagText(parsed.Description)
}

func isTagText(value string) bool {
	_, err := ParseTag(strings.TrimSpace(value))
	return err == nil
}

func isReleaseTagText(value string) bool {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(strings.ToLower(value), "release ") {
		return false
	}
	return isTagText(strings.TrimSpace(value[len("release "):]))
}

func containsStrictTag(value string) bool {
	for _, field := range strings.Fields(value) {
		field = strings.Trim(field, ".,;:()[]{}")
		if isTagText(field) {
			return true
		}
	}
	return false
}
