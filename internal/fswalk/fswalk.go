package fswalk

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/config"
	"github.com/agentic-tooling/agentwiki/internal/index"
	"github.com/agentic-tooling/agentwiki/internal/secrets"
)

type Options struct {
	Root     string
	Config   config.Config
	Ignored  map[string]bool
	OpenFile func(string) (*os.File, error)
}

type Result struct {
	Files     []index.FileRecord
	Configs   []index.ConfigRecord
	Languages map[string]int
	Errors    []index.IndexError
}

func Walk(opts Options) (Result, error) {
	openFile := opts.OpenFile
	if openFile == nil {
		openFile = os.Open
	}
	result := Result{Languages: map[string]int{}}
	err := filepath.WalkDir(opts.Root, func(absPath string, entry fs.DirEntry, walkErr error) error {
		rel, relErr := filepath.Rel(opts.Root, absPath)
		if relErr != nil {
			return relErr
		}
		repoPath := filepath.ToSlash(rel)
		if repoPath == "." {
			return nil
		}
		if walkErr != nil {
			result.Errors = append(result.Errors, index.IndexError{File: repoPath, Stage: "walk", Detail: walkErr.Error()})
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			if shouldSkipDir(repoPath, opts) {
				return filepath.SkipDir
			}
			return nil
		}
		if shouldSkipFile(repoPath, opts) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			result.Errors = append(result.Errors, index.IndexError{File: repoPath, Stage: "walk", Detail: err.Error()})
			return nil
		}
		record := classify(repoPath)
		record.SizeBytes = info.Size()
		if secrets.IsSecretLike(repoPath) {
			record.Kind = index.FileKindSecretLike
			record.SecretLike = true
			record.Hash = ""
			record.Language = ""
		} else if info.Size() <= opts.Config.MaxFileBytes {
			hash, lines, err := hashFile(absPath, openFile)
			if err != nil {
				result.Errors = append(result.Errors, index.IndexError{File: repoPath, Stage: "walk", Detail: err.Error()})
				return nil
			}
			record.Hash = hash
			record.Lines = lines
		}
		result.Files = append(result.Files, record)
		if record.Language != "" {
			result.Languages[record.Language]++
		}
		if record.Kind == index.FileKindConfig {
			result.Configs = append(result.Configs, index.ConfigRecord{Path: record.Path, Kind: "config"})
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	sort.Slice(result.Files, func(i, j int) bool { return result.Files[i].Path < result.Files[j].Path })
	sort.Slice(result.Configs, func(i, j int) bool { return result.Configs[i].Path < result.Configs[j].Path })
	return result, nil
}

func shouldSkipDir(repoPath string, opts Options) bool {
	return repoPath == ".git" || strings.HasPrefix(repoPath, ".git/") ||
		repoPath == config.DefaultWikiDir || strings.HasPrefix(repoPath, config.DefaultWikiDir+"/") ||
		repoPath == config.LegacyWikiDir || strings.HasPrefix(repoPath, config.LegacyWikiDir+"/") ||
		opts.Ignored[repoPath] || opts.Ignored[repoPath+"/"] ||
		matchesAny(repoPath, opts.Config.Exclude)
}

func shouldSkipFile(repoPath string, opts Options) bool {
	if opts.Ignored[repoPath] || matchesAny(repoPath, opts.Config.Exclude) {
		return true
	}
	if len(opts.Config.Include) == 0 {
		return false
	}
	return !matchesAny(repoPath, opts.Config.Include)
}

func matchesAny(repoPath string, patterns []string) bool {
	for _, pattern := range patterns {
		if matchGlob(pattern, repoPath) {
			return true
		}
	}
	return false
}

func matchGlob(pattern, repoPath string) bool {
	pattern = path.Clean(strings.TrimPrefix(pattern, "./"))
	repoPath = path.Clean(strings.TrimPrefix(repoPath, "./"))
	// Full segment match, where "**" spans zero or more path segments. This
	// covers bare "**"/"**/*" (all), trailing "dir/**" (dir and everything
	// beneath it), and interior "src/**/*.go".
	if matchSegments(strings.Split(pattern, "/"), strings.Split(repoPath, "/")) {
		return true
	}
	// Convenience: a slash-free pattern also matches against the basename, so
	// "*.md" matches "docs/readme.md".
	if !strings.Contains(pattern, "/") {
		matched, err := path.Match(pattern, path.Base(repoPath))
		return err == nil && matched
	}
	return false
}

// matchSegments reports whether the glob pattern segments match the path
// segments. A "**" segment matches zero or more consecutive path segments
// (including across "/"); every other segment is matched against a single path
// segment with path.Match semantics ("*" and "?" stay within one segment).
func matchSegments(pattern, name []string) bool {
	for len(pattern) > 0 {
		if pattern[0] == "**" {
			rest := pattern[1:]
			if len(rest) == 0 {
				// Trailing "**" absorbs all remaining segments (including none).
				return true
			}
			// Try consuming 0..len(name) segments with "**".
			for i := 0; i <= len(name); i++ {
				if matchSegments(rest, name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		matched, err := path.Match(pattern[0], name[0])
		if err != nil || !matched {
			return false
		}
		pattern = pattern[1:]
		name = name[1:]
	}
	return len(name) == 0
}

// hashFile streams the file exactly once, feeding every byte to the sha256 hash
// while counting lines in the same pass. Lines follows 1-based inclusive
// citation semantics: count('\n') plus one when the file is non-empty and its
// last byte is not a newline; an empty file is 0. Streaming (rather than
// slurping) keeps large files off the heap and guarantees the hash sees the
// same bytes as before this line-counting was added.
func hashFile(absPath string, openFile func(string) (*os.File, error)) (string, int, error) {
	file, err := openFile(absPath)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	hash := sha256.New()
	buf := make([]byte, 32*1024)
	newlines := 0
	nonEmpty := false
	var lastByte byte
	for {
		n, readErr := file.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if _, err := hash.Write(chunk); err != nil {
				return "", 0, err
			}
			newlines += bytes.Count(chunk, []byte{'\n'})
			lastByte = chunk[n-1]
			nonEmpty = true
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", 0, readErr
		}
	}
	lines := newlines
	if nonEmpty && lastByte != '\n' {
		lines++
	}
	return hex.EncodeToString(hash.Sum(nil)), lines, nil
}

func classify(repoPath string) index.FileRecord {
	ext := strings.ToLower(path.Ext(repoPath))
	base := strings.ToLower(path.Base(repoPath))
	record := index.FileRecord{Path: repoPath, Kind: index.FileKindSource, Language: languageForExt(ext)}
	if strings.Contains(repoPath, "vendor/") || strings.Contains(repoPath, "node_modules/") {
		record.Kind = index.FileKindVendor
		return record
	}
	if strings.Contains(repoPath, "generated") || strings.HasSuffix(base, ".gen.go") || strings.HasSuffix(base, ".pb.go") {
		record.Kind = index.FileKindGenerated
		record.Generated = true
		return record
	}
	if strings.HasSuffix(base, "_test.go") || strings.HasSuffix(base, ".test.ts") || strings.HasSuffix(base, ".test.js") || strings.Contains(repoPath, "testdata/") {
		record.Kind = index.FileKindTest
		return record
	}
	switch ext {
	case ".md", ".txt", ".rst":
		record.Kind = index.FileKindDocs
	case ".yaml", ".yml", ".json", ".toml", ".mod", ".sum":
		record.Kind = index.FileKindConfig
	case ".dockerfile":
		record.Kind = index.FileKindInfra
	}
	switch base {
	case "dockerfile", "compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml":
		record.Kind = index.FileKindInfra
	case "makefile", "justfile", ".gitignore", ".dockerignore":
		record.Kind = index.FileKindConfig
	}
	return record
}

func languageForExt(ext string) string {
	switch ext {
	case ".go":
		return "go"
	case ".ts", ".tsx":
		return "typescript"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript"
	case ".py":
		return "python"
	case ".md":
		return "markdown"
	case ".yaml", ".yml":
		return "yaml"
	case ".json":
		return "json"
	default:
		return ""
	}
}
