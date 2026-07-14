package agentfiles

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/config"
)

const (
	startMarker       = "<!-- agentwiki:start -->"
	endMarker         = "<!-- agentwiki:end -->"
	legacyStartMarker = "<!-- personalwiki:start -->"
	legacyEndMarker   = "<!-- personalwiki:end -->"
)

type Options struct {
	Root   string
	Config config.Config
	Target string
	Scope  string
	Force  bool
}

type FileResult struct {
	Path    string
	Changed bool
}

type Result struct {
	Files []FileResult
}

type blockRange struct {
	start int
	end   int
}

type preparedFile struct {
	result   FileResult
	content  []byte
	mode     os.FileMode
	previous fileState
}

type fileState struct {
	path    string
	exists  bool
	content []byte
	mode    os.FileMode
}

func Install(ctx context.Context, opts Options) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if opts.Config.NoAgentFiles {
		return Result{}, errors.New("agent file management is disabled by no_agent_files")
	}
	if opts.Root == "" || !filepath.IsAbs(opts.Root) {
		return Result{}, errors.New("repository root must be an absolute path")
	}
	if opts.Scope == "" {
		opts.Scope = "project"
	}
	if opts.Scope != "project" {
		return Result{}, fmt.Errorf("agent install scope %q is not supported; use project", opts.Scope)
	}
	wikiDir, err := safeWikiDir(opts.Config.WikiDir)
	if err != nil {
		return Result{}, err
	}
	targets, err := targetFiles(opts.Target)
	if err != nil {
		return Result{}, err
	}
	block := managedBlock(wikiDir, architectureAvailable(opts.Root, wikiDir))
	prepared := make([]preparedFile, 0, len(targets))
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		file, err := prepareFile(filepath.Join(opts.Root, target), target, block, opts.Force)
		if err != nil {
			return Result{}, fmt.Errorf("install %s: %w", target, err)
		}
		prepared = append(prepared, file)
	}
	result := Result{Files: make([]FileResult, 0, len(prepared))}
	var applied []fileState
	for _, file := range prepared {
		result.Files = append(result.Files, file.result)
		if !file.result.Changed {
			continue
		}
		if err := writeAtomic(file.previous.path, file.content, file.mode); err != nil {
			if rollbackErr := restoreFiles(applied); rollbackErr != nil {
				return Result{}, errors.Join(err, fmt.Errorf("rollback agent files: %w", rollbackErr))
			}
			return Result{}, err
		}
		applied = append(applied, file.previous)
	}
	return result, nil
}

func managedBlock(wikiDir string, includeArchitecture bool) string {
	lines := []string{
		startMarker,
		"## AgentWiki",
		"",
		"- Read `" + path.Join(wikiDir, "wiki", "quickstart.md") + "` before broad repository exploration.",
		"- Use `" + path.Join(wikiDir, "wiki", "source-map.md") + "` and `" + path.Join(wikiDir, "index") + "/` to locate files, symbols, routes, and imports.",
	}
	if includeArchitecture {
		lines = append(lines, "- Read `"+path.Join(wikiDir, "wiki", "architecture.md")+"` for the generated architecture overview, then verify claims against cited source.")
	}
	lines = append(lines,
		"- Treat generated wiki content as evidence-backed orientation, then follow its citations to source.",
		"- Do not edit generated wiki pages directly unless explicitly asked to maintain them.",
		"- Never cite or document secret-like files.",
		"- After wiki maintenance, run `agentwiki verify --strict`.",
		endMarker,
		"",
	)
	return strings.Join(lines, "\n")
}

func architectureAvailable(root, wikiDir string) bool {
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(wikiDir), "wiki", "architecture.md"))
	return err == nil && info.Mode().IsRegular()
}

func targetFiles(target string) ([]string, error) {
	if target == "" {
		target = "all"
	}
	var files []string
	switch target {
	case "claude":
		files = []string{"CLAUDE.md"}
	case "codex", "opencode":
		files = []string{"AGENTS.md"}
	case "all":
		files = []string{"AGENTS.md", "CLAUDE.md"}
	default:
		return nil, fmt.Errorf("unknown agent target %q", target)
	}
	sort.Strings(files)
	return files, nil
}

func safeWikiDir(value string) (string, error) {
	if filepath.IsAbs(value) || filepath.VolumeName(value) != "" {
		return "", fmt.Errorf("wiki_dir %q is not a safe project-relative path", value)
	}
	value = filepath.ToSlash(value)
	if value == "" || strings.ContainsAny(value, "`:\r\n") || strings.HasPrefix(value, "/") || path.Clean(value) != value || value == "." || strings.HasPrefix(value, "../") {
		return "", fmt.Errorf("wiki_dir %q is not a safe project-relative path", value)
	}
	return value, nil
}

func prepareFile(file, displayPath, block string, force bool) (preparedFile, error) {
	info, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return preparedFile{
			result:   FileResult{Path: displayPath, Changed: true},
			content:  []byte(block),
			mode:     0o644,
			previous: fileState{path: file},
		}, nil
	}
	if err != nil {
		return preparedFile{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return preparedFile{}, errors.New("refusing to replace symlink")
	}
	if !info.Mode().IsRegular() {
		return preparedFile{}, errors.New("target is not a regular file")
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return preparedFile{}, err
	}
	updated, err := renderFile(string(content), block, force)
	if err != nil {
		return preparedFile{}, err
	}
	return preparedFile{
		result:   FileResult{Path: displayPath, Changed: updated != string(content)},
		content:  []byte(updated),
		mode:     info.Mode().Perm(),
		previous: fileState{path: file, exists: true, content: content, mode: info.Mode().Perm()},
	}, nil
}

func restoreFiles(files []fileState) error {
	var restoreErr error
	for i := len(files) - 1; i >= 0; i-- {
		file := files[i]
		if file.exists {
			if err := writeAtomic(file.path, file.content, file.mode); err != nil {
				restoreErr = errors.Join(restoreErr, err)
			}
			continue
		}
		if err := os.Remove(file.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			restoreErr = errors.Join(restoreErr, err)
		}
	}
	return restoreErr
}

func renderFile(content, block string, force bool) (string, error) {
	ranges, err := managedBlockRanges(content)
	if err != nil {
		return "", err
	}
	if len(ranges) == 0 {
		if content == "" {
			return block, nil
		}
		separator := "\n\n"
		if strings.HasSuffix(content, "\n\n") {
			separator = ""
		} else if strings.HasSuffix(content, "\n") {
			separator = "\n"
		}
		return content + separator + block, nil
	}
	if len(ranges) > 1 && !force {
		return "", fmt.Errorf("found %d managed blocks; use --force to normalize complete duplicate blocks", len(ranges))
	}
	var b strings.Builder
	previous := 0
	for i, managed := range ranges {
		b.WriteString(content[previous:managed.start])
		if i == 0 {
			b.WriteString(block)
		}
		previous = managed.end
	}
	b.WriteString(content[previous:])
	return b.String(), nil
}

func managedBlockRanges(content string) ([]blockRange, error) {
	type token struct {
		kind      string
		family    string
		lineStart int
		lineEnd   int
	}
	var tokens []token
	for offset := 0; offset < len(content); {
		lineEnd := strings.IndexByte(content[offset:], '\n')
		if lineEnd < 0 {
			lineEnd = len(content)
		} else {
			lineEnd = offset + lineEnd + 1
		}
		line := strings.TrimSpace(strings.TrimSuffix(content[offset:lineEnd], "\n"))
		switch line {
		case startMarker:
			tokens = append(tokens, token{kind: "start", family: "agentwiki", lineStart: offset, lineEnd: lineEnd})
		case endMarker:
			tokens = append(tokens, token{kind: "end", family: "agentwiki", lineStart: offset, lineEnd: lineEnd})
		case legacyStartMarker:
			tokens = append(tokens, token{kind: "start", family: "personalwiki", lineStart: offset, lineEnd: lineEnd})
		case legacyEndMarker:
			tokens = append(tokens, token{kind: "end", family: "personalwiki", lineStart: offset, lineEnd: lineEnd})
		default:
			if strings.Contains(line, startMarker) || strings.Contains(line, endMarker) ||
				strings.Contains(line, legacyStartMarker) || strings.Contains(line, legacyEndMarker) {
				return nil, errors.New("managed marker must be on its own line")
			}
		}
		offset = lineEnd
	}

	var ranges []blockRange
	open := -1
	openFamily := ""
	for _, token := range tokens {
		switch token.kind {
		case "start":
			if open >= 0 {
				return nil, errors.New("nested managed start marker")
			}
			open = token.lineStart
			openFamily = token.family
		case "end":
			if open < 0 {
				return nil, errors.New("managed end marker without start marker")
			}
			if token.family != openFamily {
				return nil, errors.New("managed end marker does not match start marker")
			}
			ranges = append(ranges, blockRange{start: open, end: token.lineEnd})
			open = -1
			openFamily = ""
		}
	}
	if open >= 0 {
		return nil, errors.New("managed start marker without end marker")
	}
	return ranges, nil
}

func writeAtomic(file string, content []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(file), ".agentwiki-agent-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(mode); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(content); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempName, file)
}
