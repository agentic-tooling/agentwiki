package devworkflow

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestGHCRCleanupOnlyDeletesOnWeeklySchedule(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "ghcr-cleanup.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		On          map[string]any
		Permissions map[string]string
		Jobs        map[string]struct {
			If          string
			Permissions map[string]string
			Steps       []struct {
				Uses string
				With map[string]string
			}
		}
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	wantSchedule := []any{map[string]any{"cron": "0 6 * * 1"}}
	if _, ok := workflow.On["workflow_dispatch"]; !ok || len(workflow.On) != 2 || !reflect.DeepEqual(workflow.On["schedule"], wantSchedule) {
		t.Fatalf("expected manual and scheduled triggers only, got %v", workflow.On)
	}
	job, ok := workflow.Jobs["cleanup"]
	if !ok || len(workflow.Jobs) != 1 || job.If != "github.repository == 'agentic-tooling/agentwiki' && github.ref == 'refs/heads/main'" {
		t.Fatal("expected only the repository-scoped cleanup job")
	}
	if workflow.Permissions == nil || len(workflow.Permissions) != 0 ||
		!reflect.DeepEqual(job.Permissions, map[string]string{"packages": "write"}) {
		t.Fatal("only the cleanup job may have packages write permission")
	}
	if len(job.Steps) != 1 || job.Steps[0].Uses != "dataaxiom/ghcr-cleanup-action@d52806a0dc70b430571a37da1fde39733ffd640f" {
		t.Fatal("expected the reviewed cleanup action pinned by commit")
	}
	want := map[string]string{
		"owner":                 "agentic-tooling",
		"package":               "agentwiki",
		"keep-n-tagged":         "10",
		"delete-untagged":       "true",
		"delete-partial-images": "true",
		"delete-ghost-images":   "true",
		"validate":              "true",
		"dry-run":               "${{ github.event_name != 'schedule' }}",
	}
	if got := job.Steps[0].With; !reflect.DeepEqual(got, want) {
		t.Fatalf("cleanup must protect ten tagged images and keep manual runs in preview mode, got %v", got)
	}
}
