package devworkflow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseDocsVerifiedInstallerSnippetContract(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "docs", "releases.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, want := range []string{
		`trap 'rm -rf "$tmp"' EXIT`,
		`count=$(awk '$2 == "install.sh" { count++ } END { print count + 0 }' "$tmp/SHA256SUMS")`,
		`expected=$(awk '$2 == "install.sh" { print $1 }' "$tmp/SHA256SUMS")`,
		`[ "$count" -eq 1 ]`,
		`""|*[!0123456789abcdef]*) exit 1 ;;`,
		`[ "${#expected}" -eq 64 ]`,
		`actual=$(sha256sum "$tmp/install.sh" | awk '{ print $1 }')`,
		`actual=$(shasum -a 256 "$tmp/install.sh" | awk '{ print $1 }')`,
		`[ "$expected" = "$actual" ]`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("docs/releases.md missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, `trap 'rm -rf \"$tmp\"' EXIT`) {
		t.Fatalf("docs/releases.md trap must render real double quotes, not backslash-escaped quotes")
	}
}
