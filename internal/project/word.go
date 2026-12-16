package project

import (
	"context"
	"errors"

	"github.com/agentic-tooling/agentwiki/internal/wordexport"
)

// ExportWord converts one approved review and its local diagrams to Word.
func (w *Workspace) ExportWord(ctx context.Context, id string, options wordexport.Options) (err error) {
	root, err := w.openProject(id)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	return wordexport.Export(ctx, root, options)
}
