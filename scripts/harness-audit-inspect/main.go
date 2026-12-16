package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	defaultStateDir     = ".agentwiki"
	legacyStateDir      = ".personalwiki"
	defaultLocationFile = defaultStateDir + "/location"
	legacyLocationFile  = legacyStateDir + "/location"
)

type runRecord struct {
	Harness        string `json:"harness"`
	Page           string `json:"page"`
	Section        string `json:"section"`
	Purpose        string `json:"purpose"`
	Attempt        int    `json:"attempt"`
	Validation     string `json:"validation"`
	PromptBytes    int    `json:"prompt_bytes"`
	DurationMillis int64  `json:"duration_ms"`
	ExitCode       int    `json:"exit_code"`
	Error          string `json:"error"`
	Started        string `json:"started_at"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("harness-audit-inspect", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	repo := fs.String("repo", ".", "repository root")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("inspect: unexpected positional argument %q", fs.Arg(0))
	}
	records, err := inspect(*repo)
	if err != nil {
		return err
	}
	for _, line := range records {
		fmt.Println(line)
	}
	return nil
}

func inspect(repo string) ([]string, error) {
	if strings.TrimSpace(repo) == "" {
		return nil, fmt.Errorf("repo path is empty")
	}
	root, err := os.OpenRoot(repo)
	if err != nil {
		return nil, fmt.Errorf("open repository root %s: %w", repo, err)
	}
	defer func() { _ = root.Close() }()

	baseDir, err := wikiBaseDir(root)
	if err != nil {
		return nil, err
	}
	runsDir := filepath.Join(baseDir, "runs")
	info, err := lstatNoSymlinks(root, runsDir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("runs path %s is not a directory", runsDir)
	}
	runs, err := root.Open(runsDir)
	if err != nil {
		return nil, fmt.Errorf("read harness audit directory %s: %w", runsDir, err)
	}
	defer func() { _ = runs.Close() }()
	entries, err := runs.ReadDir(-1)
	if err != nil {
		return nil, fmt.Errorf("read harness audit directory %s: %w", runsDir, err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var lines []string
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("harness audit entry %s must not be a symlink", filepath.Join(runsDir, entry.Name()))
		}
		if !entry.IsDir() {
			continue
		}
		runDir := filepath.Join(runsDir, entry.Name())
		if _, err := lstatNoSymlinks(root, runDir); err != nil {
			return nil, err
		}
		result := filepath.Join(runDir, "result.json")
		record, err := readRunRecord(root, result)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		lines = append(lines, formatRecord(record))
	}
	if len(lines) == 0 {
		return nil, fmt.Errorf("no harness audit records found in %s", runsDir)
	}
	return lines, nil
}

func wikiBaseDir(root *os.Root) (string, error) {
	stateDir, locationFile, err := discoverStateDir(root)
	if err != nil {
		return "", err
	}
	wikiDir := stateDir
	configInfo, err := lstatNoSymlinks(root, stateDir)
	if err != nil {
		return "", err
	}
	if !configInfo.IsDir() {
		return "", fmt.Errorf("config path %s is not a directory", stateDir)
	}
	locationPath := filepath.FromSlash(locationFile)
	info, err := lstatNoSymlinks(root, locationPath)
	if err == nil {
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("config location %s must be a real regular file", locationPath)
		}
		content, err := root.ReadFile(locationPath)
		if err != nil {
			return "", fmt.Errorf("read config location %s: %w", locationPath, err)
		}
		wikiDir = strings.TrimSpace(string(content))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("inspect config location %s: %w", locationPath, err)
	}
	clean, err := safeProjectRelativeDir(wikiDir)
	if err != nil {
		return "", fmt.Errorf("invalid wiki location %q: %w", wikiDir, err)
	}
	info, err = lstatNoSymlinks(root, clean)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("wiki path %s is not a directory", clean)
	}
	return clean, nil
}

func discoverStateDir(root *os.Root) (string, string, error) {
	defaultActive, err := existsNoSymlink(root, defaultStateDir)
	if err != nil {
		return "", "", err
	}
	legacyActive, err := existsNoSymlink(root, legacyStateDir)
	if err != nil {
		return "", "", err
	}
	if defaultActive && legacyActive {
		return "", "", fmt.Errorf("both %s and %s contain AgentWiki state; remove one after choosing which state to keep", defaultStateDir, legacyStateDir)
	}
	if legacyActive {
		return legacyStateDir, legacyLocationFile, nil
	}
	return defaultStateDir, defaultLocationFile, nil
}

func existsNoSymlink(root *os.Root, path string) (bool, error) {
	info, err := lstatNoSymlinks(root, path)
	if err == nil {
		return info.IsDir(), nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func safeProjectRelativeDir(value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("path is empty")
	}
	if filepath.IsAbs(value) {
		return "", fmt.Errorf("path must be project-relative")
	}
	clean := filepath.Clean(filepath.FromSlash(value))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes repository root")
	}
	return clean, nil
}

func lstatNoSymlinks(root *os.Root, path string) (os.FileInfo, error) {
	clean, err := safeProjectRelativeDir(path)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(clean, string(filepath.Separator))
	current := ""
	var info os.FileInfo
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, err = root.Lstat(current)
		if err != nil {
			return nil, fmt.Errorf("inspect path %s: %w", current, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("path %s must not contain symlinks", current)
		}
		if i < len(parts)-1 && !info.IsDir() {
			return nil, fmt.Errorf("path component %s is not a directory", current)
		}
	}
	return info, nil
}

func readRunRecord(root *os.Root, path string) (runRecord, error) {
	info, err := lstatNoSymlinks(root, path)
	if err != nil {
		return runRecord{}, err
	}
	if !info.Mode().IsRegular() {
		return runRecord{}, fmt.Errorf("audit record %s must be a real regular file", path)
	}
	content, err := root.ReadFile(path)
	if err != nil {
		return runRecord{}, fmt.Errorf("read audit record %s: %w", path, err)
	}
	var record runRecord
	if err := json.Unmarshal(content, &record); err != nil {
		return runRecord{}, fmt.Errorf("parse audit record %s: %w", path, err)
	}
	if strings.TrimSpace(record.Harness) == "" {
		return runRecord{}, fmt.Errorf("audit record %s is missing required field harness", path)
	}
	if strings.TrimSpace(record.Page) == "" {
		return runRecord{}, fmt.Errorf("audit record %s is missing required field page", path)
	}
	if strings.TrimSpace(record.Started) == "" {
		return runRecord{}, fmt.Errorf("audit record %s is missing required field started_at", path)
	}
	if record.Purpose == "" {
		record.Purpose = "legacy"
	}
	return record, nil
}

func formatRecord(record runRecord) string {
	validation := "passed"
	if record.ExitCode != 0 {
		validation = "not-run"
	} else if record.Error != "" {
		validation = "failed"
	}
	switch record.Validation {
	case "passed", "failed":
		validation = record.Validation
	case "not_run":
		validation = "not-run"
	}
	line := fmt.Sprintf("started=%s harness=%s page=%s purpose=%s attempt=%d exit=%d validation=%s",
		safeField(record.Started), safeField(record.Harness), safeField(record.Page), safeField(record.Purpose), record.Attempt, record.ExitCode, validation)
	if record.Section != "" {
		line += fmt.Sprintf(" section=%s prompt_bytes=%d duration_ms=%d", safeField(record.Section), record.PromptBytes, record.DurationMillis)
	}
	if validation == "failed" {
		line += " failure=strict-validation error=[redacted]"
	}
	return line
}

func safeField(value string) string {
	const maxBytes = 200
	if len(value) > maxBytes {
		value = value[:maxBytes] + "..."
	}
	return strconv.QuoteToASCII(value)
}
