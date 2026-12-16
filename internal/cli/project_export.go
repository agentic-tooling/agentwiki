package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/agentic-tooling/agentwiki/internal/project"
	"github.com/agentic-tooling/agentwiki/internal/wordexport"
)

func runProjectExport(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("project export", flag.ContinueOnError)
	flags.SetOutput(stderr)
	docs := flags.String("docs", "", "documentation repository root")
	var options wordexport.Options
	flags.StringVar(&options.OutputPath, "output", "", "destination .docx file")
	flags.StringVar(&options.ReferenceDOCX, "reference", "", "optional local Word reference document")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *docs == "" || !strings.EqualFold(filepath.Ext(options.OutputPath), ".docx") || flags.NArg() != 1 {
		_, _ = fmt.Fprintln(stderr, "project export: expected --docs DIR, --output FILE.docx, and one project ID")
		return 2
	}
	workspace, err := project.Open(*docs)
	if err == nil {
		err = errors.Join(workspace.ExportWord(ctx, flags.Arg(0), options), workspace.Close())
	}
	if err == nil {
		_, err = fmt.Fprintln(stdout, options.OutputPath)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "project export: %v\n", err)
		return 1
	}
	return 0
}
