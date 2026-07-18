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

func TestNativeArtifactsWorkflowContract(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "native-artifacts.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, want := range []string{
		"name: Native Artifacts",
		"pull_request:",
		"workflow_dispatch:",
		"workflow_call:",
		"permissions:\n  contents: read",
		"go run ./scripts/release-artifacts matrix",
		"matrix: ${{ fromJSON(needs.plan.outputs.matrix) }}",
		"runs-on: ${{ matrix.runner }}",
		"test \"$(go env GOOS)\" = \"${{ matrix.goos }}\"",
		"test \"$(go env GOARCH)\" = \"${{ matrix.goarch }}\"",
		"CGO_ENABLED=1 go build -trimpath -ldflags \"$ldflags\" -o \"$binary\" ./cmd/agentwiki",
		"go run ./scripts/release-artifacts ldflags --version \"$VERSION\" --revision \"$REVISION\" --build-time \"$BUILD_TIME\"",
		"grep -F \"agentwiki ${VERSION#v}\" build/version.txt",
		"grep -F \"commit:  $REVISION\" build/version.txt",
		"grep -F \"built:   $BUILD_TIME\" build/version.txt",
		"grep -F \"os/arch: ${{ matrix.goos }}/${{ matrix.goarch }}\" build/version.txt",
		"go run ./scripts/release-artifacts package --version \"$VERSION\" --target \"${{ matrix.target }}\" --binary \"$binary\" --license LICENSE --install INSTALL.md --source-date \"$BUILD_TIME\" --out dist",
		"cp scripts/install.sh dist/install.sh",
		"go run ./scripts/release-artifacts checksums --dir dist --installer dist/install.sh --out dist/SHA256SUMS",
		"go run ./scripts/release-artifacts verify-checksums --dir dist --checksums dist/SHA256SUMS",
		"uses: actions/checkout@34e114876b0b11c390a56381ad16ebd13914f8d5 # v4.3.1",
		"uses: actions/setup-go@4a3601121dd01d1626a1e23e37211e3254c1c06c # v6.4.0",
		"uses: actions/upload-artifact@043fb46d1a93c77aae656e7c1c64a875d1fc6a0a # v7.0.1",
		"uses: actions/download-artifact@3e5f45b2cfb9172054b4087a40e8e0b5a5461e7c # v8.0.1",
		"persist-credentials: false",
		"go-version-file: go.mod",
		"dist/install.sh",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("native artifacts workflow missing %q:\n%s", want, text)
		}
	}
	for _, forbidden := range []string{
		"actions/checkout@v4",
		"actions/checkout@v4.3.1",
		"actions/setup-go@v6",
		"actions/setup-go@v6.4.0",
		"actions/upload-artifact@v7",
		"actions/upload-artifact@v7.0.1",
		"actions/download-artifact@v8",
		"actions/download-artifact@v8.0.1",
		"persist-credentials: true",
		"permissions: write-all",
		"permissions: read-all",
		"contents: write",
		"packages: write",
		"id-token: write",
		": write",
		"gh release",
		"ghcr.io",
		"docker push",
		"git tag",
		"GOOS=",
		"GOARCH=",
		"ubuntu-24.04-arm",
		"macos-15-intel",
		"macos-15",
		"windows-2025",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("native artifacts workflow contains forbidden content %q:\n%s", forbidden, text)
		}
	}
}
