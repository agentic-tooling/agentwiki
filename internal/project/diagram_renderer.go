package project

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/agentic-tooling/agentwiki/internal/harness"
)

const diagramRendererTimeout = 30 * time.Second
const maxDiagramPNG = 8 << 20

type diagramApproval struct {
	SourceSHA256 string `json:"source_sha256"`
	ImageSHA256  string `json:"image_sha256"`
	Caption      string `json:"caption"`
}

// diagramAssets renders a project-owned Mermaid source with an explicit local
// mmdc-compatible executable, returning the image and its Word export record.
func diagramAssets(ctx context.Context, renderer, puppeteerConfig, stem, source, caption string) (_ []draftArtifact, err error) {
	executable, err := exec.LookPath(renderer)
	if err != nil {
		return nil, fmt.Errorf("local Mermaid renderer %q is unavailable", renderer)
	}
	executable, err = filepath.Abs(executable)
	if err != nil {
		return nil, err
	}
	args := []string{"-i", "diagram.mmd", "-o", "diagram.png", "-b", "white"}
	if puppeteerConfig != "" {
		config, err := filepath.Abs(puppeteerConfig)
		if err != nil {
			return nil, err
		}
		info, err := os.Lstat(config)
		if err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("Chromium configuration must be a local regular file")
		}
		args = append(args, "-p", config)
	}
	dir, err := os.MkdirTemp("", "agentwiki-mermaid-*")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	if err := os.WriteFile(filepath.Join(dir, "diagram.mmd"), []byte(source), 0o600); err != nil {
		return nil, err
	}
	result, err := (harness.ExecRunner{}).Run(ctx, dir, executable, args, nil, "", diagramRendererTimeout)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return nil, fmt.Errorf("local Mermaid renderer: %w", err)
		}
		return nil, fmt.Errorf("local Mermaid renderer failed (exit %d)", result.ExitCode)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	image, exists, err := readDiagramBytes(root, "diagram.png", maxDiagramPNG)
	if err != nil {
		return nil, fmt.Errorf("read rendered PNG: %w", err)
	}
	if !exists {
		return nil, errors.New("local Mermaid renderer did not produce a PNG")
	}
	config, err := png.DecodeConfig(bytes.NewReader(image))
	if err != nil || config.Width > 8192 || config.Height > 8192 || config.Width*config.Height > 16_000_000 {
		return nil, errors.New("renderer returned an invalid or oversized PNG")
	}
	if _, err := png.Decode(bytes.NewReader(image)); err != nil {
		return nil, errors.New("renderer returned an invalid PNG")
	}
	approval := diagramApproval{SourceSHA256: digestText(source), ImageSHA256: digestText(string(image)), Caption: caption}
	data, err := json.MarshalIndent(approval, "", "  ")
	if err != nil {
		return nil, err
	}
	return []draftArtifact{{stem + ".png", string(image)}, {stem + ".json", string(data) + "\n"}}, nil
}

func readDiagramBytes(root *os.Root, name string, maxBytes int64) (_ []byte, exists bool, err error) {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, false, fmt.Errorf("%s must be a regular file within the diagram size limit", name)
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, false, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	content, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(content)) > maxBytes {
		return nil, false, fmt.Errorf("%s exceeds the diagram size limit", name)
	}
	return content, true, nil
}
