package project

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

type draftArtifact struct{ name, data string }

func (w *Workspace) stageProjectDraft(id string, artifacts []draftArtifact) (_ string, err error) {
	if _, err := projectPath(id); err != nil {
		return "", err
	}
	for _, dir := range []string{localDir, filepath.Join(localDir, id)} {
		if err := ensureDirectory(w.root, dir, 0o700); err != nil {
			return "", err
		}
	}
	local, err := w.openLocal(id)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, local.Close()) }()
	if err := ensureDirectory(local, "drafts", 0o700); err != nil {
		return "", err
	}
	draft := filepath.Join("drafts", "run-"+strings.ToLower(rand.Text()))
	if err := local.Mkdir(draft, 0o700); err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, local.RemoveAll(draft))
		}
	}()
	for _, artifact := range artifacts {
		if artifact.name == "." || !fs.ValidPath(artifact.name) || strings.Contains(artifact.name, `\`) {
			return "", fmt.Errorf("invalid draft artifact path %q", artifact.name)
		}
		name := filepath.Join(draft, filepath.FromSlash(artifact.name))
		if err := local.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			return "", err
		}
		if err := createText(local, name, artifact.data, 0o600); err != nil {
			return "", err
		}
	}
	return filepath.Join(localDir, id, draft), nil
}

func (w *Workspace) readDraftDiagram(id, draft, diagram string) (_ []draftArtifact, err error) {
	root, err := w.openDraft(id, draft)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	if err := checkDirectory(root, "diagrams"); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var files []draftArtifact
	for _, format := range []struct {
		extension string
		limit     int64
	}{{".mmd", 1 << 20}, {".png", maxDiagramPNG}, {".json", 4 << 10}} {
		name := "diagrams/" + diagram + format.extension
		data, exists, err := readDiagramBytes(root, filepath.FromSlash(name), format.limit)
		if err != nil {
			return nil, err
		}
		if exists {
			files = append(files, draftArtifact{name, string(data)})
		}
	}
	return files, nil
}
