package devworkflow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPRTitleWorkflowContract(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "pr-title.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, want := range []string{
		"name: PR Title",
		"pull_request:",
		"types: [opened, edited, reopened, synchronize]",
		"permissions:\n  contents: read",
		"runs-on: ubuntu-latest",
		"uses: actions/checkout@34e114876b0b11c390a56381ad16ebd13914f8d5 # v4.3.1",
		"persist-credentials: false",
		"uses: actions/setup-go@4a3601121dd01d1626a1e23e37211e3254c1c06c # v6.4.0",
		"go-version-file: go.mod",
		"PR_TITLE: ${{ github.event.pull_request.title }}",
		"printf '%s\\n' \"$PR_TITLE\" | go run ./scripts/release-policy validate-subject --pr-title",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("PR title workflow missing %q:\n%s", want, text)
		}
	}
	for _, forbidden := range []string{
		"actions/checkout@v4",
		"actions/checkout@v4.3.1",
		"actions/checkout@34e114876b0b11c390a56381ad16ebd13914f8d5\n",
		"actions/setup-go@v6",
		"actions/setup-go@v6.4.0",
		"actions/setup-go@4a3601121dd01d1626a1e23e37211e3254c1c06c\n",
		"persist-credentials: true",
		"permissions: write-all",
		"permissions: read-all",
		"contents: write",
		"pull-requests: write",
		": write",
		"docker push",
		"gh release",
		"GITHUB_TOKEN",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("PR title workflow contains forbidden content %q:\n%s", forbidden, text)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "run:") && strings.Contains(trimmed, "github.event.pull_request.title") {
			t.Fatalf("PR title must not be interpolated directly into shell source:\n%s", text)
		}
	}
}
