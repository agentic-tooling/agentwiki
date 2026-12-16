package project

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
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
	return readDiagramArtifacts(root, diagram)
}

func (w *Workspace) readDraftInfrastructure(id, draft string, bundle EvidenceBundle) (_ []draftArtifact, err error) {
	root, err := w.openDraft(id, draft)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	var files []draftArtifact
	input, err := readInfrastructure(root)
	if err != nil {
		return nil, err
	}
	if input != nil {
		if err := validateInfrastructure(*input); err != nil {
			return nil, err
		}
		if !infrastructureRevisionsMatch(*input, bundle.Snapshot) {
			return nil, errors.New("carried infrastructure attestation does not match the selected snapshot revisions")
		}
		if err := validateInfrastructureCitations(*input, bundle); err != nil {
			return nil, err
		}
		portable, err := yaml.Marshal(input)
		if err != nil {
			return nil, err
		}
		files = append(files, draftArtifact{infrastructureInput, string(portable)})
	}
	assets, err := readDiagramArtifacts(root, infrastructureSection)
	if err != nil {
		return nil, err
	}
	return append(files, assets...), nil
}

func readDiagramArtifacts(root *os.Root, diagram string) ([]draftArtifact, error) {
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
