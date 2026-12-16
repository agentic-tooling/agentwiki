// Package wordexport converts approved project reviews to Word with local Pandoc.
package wordexport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxMarkdown = 2 << 20
	maxDOCX     = 64 << 20
)

// Options identifies the destination Word file.
// ReferenceDOCX optionally supplies a local Pandoc reference document.
type Options struct {
	OutputPath    string
	ReferenceDOCX string
}

// Export reads review.md and its approved diagrams from a caller-owned project
// root and writes a .docx atomically. It leaves the inputs unchanged.
func Export(ctx context.Context, root *os.Root, options Options) error {
	if !strings.EqualFold(filepath.Ext(options.OutputPath), ".docx") {
		return errors.New("a .docx output path is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	markdown, err := readFile(root, "review.md", maxMarkdown)
	if err != nil {
		return fmt.Errorf("read approved review.md: %w", err)
	}
	diagrams, err := loadDiagrams(root)
	if err != nil {
		return err
	}

	executable, err := exec.LookPath("pandoc")
	if err != nil {
		return fmt.Errorf("install Pandoc locally to export to Word: %w", err)
	}
	workDir, err := os.MkdirTemp("", "agentwiki-word-")
	if err != nil {
		return fmt.Errorf("create Word export staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	reference, err := stageReference(workDir, options.ReferenceDOCX, options.OutputPath)
	if err != nil {
		return err
	}
	jsonSource, err := runPandoc(ctx, executable, workDir, markdown,
		"--from=markdown-yaml_metadata_block-pandoc_title_block-native_divs-native_spans", "--to=json")
	if err != nil {
		return fmt.Errorf("parse approved review Markdown: %w", err)
	}
	prepared, err := prepareReview(jsonSource, diagrams)
	if err != nil {
		return err
	}

	args := []string{"--from=json", "--to=docx", "--toc", "--toc-depth=3"}
	if reference != "" {
		args = append(args, "--reference-doc="+reference)
	}
	word, err := runPandoc(ctx, executable, workDir, prepared, args...)
	if err != nil {
		return fmt.Errorf("convert approved review to Word: %w", err)
	}
	word, err = finishDocument(word, diagrams, reference == "")
	if err != nil {
		return fmt.Errorf("finish Word document: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeOutput(options.OutputPath, word)
}

func runPandoc(ctx context.Context, executable, workDir string, input []byte, args ...string) ([]byte, error) {
	args = append([]string{"--sandbox", "--fail-if-warnings", "--data-dir=" + workDir}, args...)
	command := exec.CommandContext(ctx, executable, args...)
	command.Dir = workDir
	command.Env = []string{}
	command.Stdin = bytes.NewReader(input)
	command.WaitDelay = 2 * time.Second
	output, err := command.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return nil, fmt.Errorf("pandoc: %w: %s", err, bytes.TrimSpace(exitErr.Stderr))
	}
	return output, err
}

func readFile(source *os.Root, name string, maxBytes int64) ([]byte, error) {
	info, err := source.Stat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, fmt.Errorf("%s must be a regular file no larger than %d bytes", name, maxBytes)
	}
	file, err := source.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", name, maxBytes)
	}
	return data, nil
}

func writeOutput(destination string, docx []byte) error {
	file, err := os.CreateTemp(filepath.Dir(destination), ".agentwiki-word-*.docx")
	if err != nil {
		return fmt.Errorf("stage Word output: %w", err)
	}
	defer func() { _ = os.Remove(file.Name()) }()
	_, writeErr := file.Write(docx)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("write Word output: %w", err)
	}
	if err := os.Rename(file.Name(), destination); err != nil {
		return fmt.Errorf("publish Word output: %w", err)
	}
	return nil
}
