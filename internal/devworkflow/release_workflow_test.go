package devworkflow

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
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
		"fetch-depth: 0",
		"persist-credentials: false",
		"uses: actions/setup-go@4a3601121dd01d1626a1e23e37211e3254c1c06c # v6.4.0",
		"go-version-file: go.mod",
		"PR_TITLE: ${{ github.event.pull_request.title }}",
		"printf '%s\\n' \"$PR_TITLE\" | go run ./scripts/release-policy validate-subject --pr-title",
		"PR_BASE: ${{ github.event.pull_request.base.sha }}",
		"PR_HEAD: ${{ github.event.pull_request.head.sha }}",
		"set -euo pipefail",
		"git log -z --format='%H%x00%P%x00%s%x00%B' \"$PR_BASE..$PR_HEAD\" -- | go run ./scripts/release-policy validate-history",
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
	uploads := strings.Split(text, "uses: actions/upload-artifact@")[1:]
	if len(uploads) != 2 {
		t.Fatalf("expected archive and checksum uploads, got %d", len(uploads))
	}
	for _, upload := range uploads {
		step, _, _ := strings.Cut(upload, "\n      - ")
		if !strings.Contains(step, "\n          retention-days: ${{ github.event_name == 'pull_request' && 2 || 7 }}\n") {
			t.Fatal("each native upload must expire after two days for PRs and seven days otherwise")
		}
	}
	for _, want := range []string{
		"name: Native Artifacts",
		"pull_request:",
		"workflow_dispatch:",
		"workflow_call:",
		"source_ref:",
		"permissions:\n  contents: read",
		"go run ./scripts/release-artifacts matrix",
		"ref: ${{ inputs.source_ref || github.sha }}",
		"fetch-depth: 0",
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

func TestReleaseWorkflowContract(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, want := range []string{
		"name: Release",
		"branches: [main]",
		"tags: [\"v*\"]",
		"workflow_dispatch:",
		"publish_github_release:",
		"publish_container:",
		"concurrency:\n  group: release-mutation\n  cancel-in-progress: false",
		"permissions:\n  contents: read",
		"permissions:\n      contents: write",
		"permissions:\n      contents: read\n      packages: write",
		"uses: actions/checkout@34e114876b0b11c390a56381ad16ebd13914f8d5 # v4.3.1",
		"uses: actions/setup-go@4a3601121dd01d1626a1e23e37211e3254c1c06c # v6.4.0",
		"uses: actions/download-artifact@3e5f45b2cfb9172054b4087a40e8e0b5a5461e7c # v8.0.1",
		"uses: docker/login-action@af1e73f918a031802d376d3c8bbc3fe56130a9b0 # v4.4.0",
		"uses: docker/setup-qemu-action@96fe6ef7f33517b61c61be40b68a1882f3264fb8 # v4.2.0",
		"uses: docker/setup-buildx-action@bb05f3f5519dd87d3ba754cc423b652a5edd6d2c # v4.2.0",
		"uses: docker/build-push-action@53b7df96c91f9c12dcc8a07bcb9ccacbed38856a # v7.3.0",
		"persist-credentials: false",
		"fetch-depth: 0",
		"GH_TOKEN: ${{ github.token }}",
		"release_remote=\"https://x-access-token:${GH_TOKEN}@github.com/${GITHUB_REPOSITORY}.git\"",
		"git fetch --force --tags \"$release_remote\" '+refs/tags/*:refs/tags/*'",
		"tag=\"v0.0.1\"",
		"git log -z --format='%H%x00%P%x00%s%x00%B' \"$range\" -- | go run ./scripts/release-policy next-version --latest \"$latest\" --git-log",
		"release_needed=false",
		"go run ./scripts/release-policy validate-tag \"$tag\"",
		"git cat-file -e \"refs/tags/$tag^{tag}\"",
		"if [ \"$EVENT_NAME\" = \"workflow_dispatch\" ]; then",
		"revision=\"$(git rev-parse --verify \"refs/tags/$tag^{commit}\")\"",
		"source_ref=\"$revision\"",
		"event_revision=\"$(git rev-parse \"$EVENT_SHA^{}\")\"",
		"git ls-remote --exit-code --tags \"$release_remote\" \"refs/tags/$RELEASE_TAG\"",
		"git tag -a \"$RELEASE_TAG\" \"$RELEASE_REVISION\" -m \"Release $RELEASE_TAG\"",
		"git push \"https://x-access-token:${GH_TOKEN}@github.com/${GITHUB_REPOSITORY}.git\" \"refs/tags/$RELEASE_TAG:refs/tags/$RELEASE_TAG\"",
		"test -z \"$(gofmt -l ./cmd ./internal ./scripts)\"",
		"go vet ./...",
		"CGO_ENABLED=1 go test -count=1 ./...",
		"CGO_ENABLED=1 go build ./...",
		"uses: ./.github/workflows/native-artifacts.yml",
		"source_ref: ${{ needs.resolve.outputs.source_ref }}",
		"go run ./scripts/release-artifacts verify-assets --version \"$RELEASE_TAG\" --dir dist --checksums dist/SHA256SUMS",
		"gh release view \"$RELEASE_TAG\"",
		"gh release create \"$RELEASE_TAG\" dist/* --title \"AgentWiki $RELEASE_TAG\" --generate-notes --verify-tag",
		"ensure_tag_absent()",
		"if docker buildx imagetools inspect \"$ref\" >\"$inspect_output\" 2>&1; then",
		"grep -Eiq 'not found|manifest unknown|name unknown|repository does not exist' \"$inspect_output\"",
		"could not determine tag existence for $ref; refusing to continue",
		"ensure_tag_absent \"$IMAGE:$RELEASE_TAG\"",
		"ensure_tag_absent \"$IMAGE:sha-$RELEASE_REVISION\"",
		"platforms: linux/amd64,linux/arm64",
		"ghcr.io/agentic-tooling/agentwiki:${{ needs.resolve.outputs.tag }}",
		"ghcr.io/agentic-tooling/agentwiki:sha-${{ needs.resolve.outputs.revision }}",
		"VERSION=${{ needs.resolve.outputs.tag }}",
		"REVISION=${{ needs.resolve.outputs.revision }}",
		"BUILD_DATE=${{ needs.resolve.outputs.build_time }}",
		"org.opencontainers.image.source=https://github.com/agentic-tooling/agentwiki",
		"org.opencontainers.image.licenses=MIT",
		"provenance: true",
		"sbom: true",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("release workflow missing %q:\n%s", want, text)
		}
	}
	assertBefore(t, text, "quality:", "create-tag:")
	assertBefore(t, text, "create-tag:", "native-artifacts:")
	assertBefore(t, text, "verify-assets:", "github-release:")
	resolveBlock := jobBlock(t, text, "\n  resolve:", "\n  quality:")
	assertBefore(t, resolveBlock, `if [[ ! "$tag" =~ $V0_TAG_PATTERN ]]; then`, "uses: actions/checkout@")
	assertBefore(t, resolveBlock, `if [[ ! "$candidate" =~ $V0_TAG_PATTERN ]]; then`, `tag="v0.0.1"`)
	assertBefore(t, resolveBlock, `if [ "$release_needed" = "true" ]; then`+"\n"+`            if [[ ! "$tag" =~ $V0_TAG_PATTERN ]]; then`, `printf 'tag=%s\n'`)
	if !strings.Contains(resolveBlock, `ref: ${{ (github.event_name == 'workflow_dispatch' || github.ref_type == 'tag') && 'refs/heads/main' || github.sha }}`) {
		t.Fatal("tag pushes and dispatch must resolve against policy code from main")
	}
	createTagBlock := jobBlock(t, text, "\n  create-tag:", "\n  native-artifacts:")
	assertBefore(t, createTagBlock, `if [[ ! "$RELEASE_TAG" =~ $V0_TAG_PATTERN ]]; then`, "git tag -a")
	containerBlock := text[strings.Index(text, "\n  container:"):]
	assertBefore(t, containerBlock, `if [[ ! "$RELEASE_TAG" =~ $V0_TAG_PATTERN ]]; then`, "uses: docker/build-push-action@")
	for _, forbidden := range []string{
		"actions/checkout@v4",
		"actions/setup-go@v6",
		"actions/download-artifact@v8",
		"docker/login-action@v4",
		"docker/setup-qemu-action@v4",
		"docker/setup-buildx-action@v4",
		"docker/build-push-action@v7",
		"persist-credentials: true",
		"git fetch --force --tags origin '+refs/tags/*:refs/tags/*'",
		"git fetch --force --tags origin",
		"git remote set-url",
		"credential.helper",
		"insteadOf",
		"permissions: write-all",
		"permissions: read-all",
		"id-token: write",
		"git push --force",
		"git push -f",
		"--force-with-lease",
		"gh release upload",
		"--clobber",
		"--notes \"AgentWiki $RELEASE_TAG\"",
		":latest",
		":${{ github.ref_name }}",
		":${{ github.sha }}",
		"tags: latest",
		"tags: |\n            latest",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("release workflow contains forbidden content %q:\n%s", forbidden, text)
		}
	}
	dispatchBlockStart := strings.Index(text, `if [ "$EVENT_NAME" = "workflow_dispatch" ]; then`)
	tagBlockStart := strings.Index(text, `elif [ "$REF_TYPE" = "tag" ]; then`)
	if dispatchBlockStart < 0 || tagBlockStart < 0 || dispatchBlockStart >= tagBlockStart {
		t.Fatalf("could not locate dispatch and tag resolution blocks")
	}
	dispatchBlock := text[dispatchBlockStart:tagBlockStart]
	if strings.Contains(dispatchBlock, "EVENT_SHA") || strings.Contains(dispatchBlock, "event_revision") {
		t.Fatalf("workflow_dispatch backfill must not depend on event SHA:\n%s", dispatchBlock)
	}
	if got := strings.Count(text, `git fetch --force --tags "$release_remote" '+refs/tags/*:refs/tags/*'`); got != 2 {
		t.Fatalf("release workflow authenticated tag fetch count = %d, want 2:\n%s", got, text)
	}
	if got := strings.Count(text, `release_remote="https://x-access-token:${GH_TOKEN}@github.com/${GITHUB_REPOSITORY}.git"`); got != 2 {
		t.Fatalf("release workflow authenticated remote setup count = %d, want 2:\n%s", got, text)
	}
	verifyAssetsBlock := jobBlock(t, text, "verify-assets:", "github-release:")
	if want := "if: ${{ always() && needs.resolve.outputs.release_needed == 'true' && needs.native-artifacts.result == 'success' }}"; !strings.Contains(verifyAssetsBlock, want) {
		t.Fatalf("verify-assets job missing exact if condition %q:\n%s", want, verifyAssetsBlock)
	}
	githubReleaseBlock := jobBlock(t, text, "github-release:", "container:")
	if want := "if: ${{ always() && needs.resolve.outputs.release_needed == 'true' && needs.resolve.outputs.publish_github_release == 'true' && needs.verify-assets.result == 'success' }}"; !strings.Contains(githubReleaseBlock, want) {
		t.Fatalf("github-release job missing exact if condition %q:\n%s", want, githubReleaseBlock)
	}
	for _, want := range []string{
		"uses: actions/checkout@34e114876b0b11c390a56381ad16ebd13914f8d5 # v4.3.1",
		"ref: ${{ needs.resolve.outputs.source_ref }}",
		"fetch-depth: 0",
		"persist-credentials: false",
		"uses: actions/download-artifact@3e5f45b2cfb9172054b4087a40e8e0b5a5461e7c # v8.0.1",
		"gh release create \"$RELEASE_TAG\" dist/* --title \"AgentWiki $RELEASE_TAG\" --generate-notes --verify-tag",
	} {
		if !strings.Contains(githubReleaseBlock, want) {
			t.Fatalf("github-release job missing %q:\n%s", want, githubReleaseBlock)
		}
	}
	assertBefore(t, githubReleaseBlock, "uses: actions/checkout@", "gh release create")
	assertBefore(t, githubReleaseBlock, "persist-credentials: false", "gh release create")
	assertBefore(t, githubReleaseBlock, `if [[ ! "$RELEASE_TAG" =~ $V0_TAG_PATTERN ]]; then`, "gh release create")
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "run:") && (strings.Contains(trimmed, "inputs.tag") || strings.Contains(trimmed, "github.ref_name")) {
			t.Fatalf("release workflow must pass tag/ref text through env, not direct shell interpolation:\n%s", text)
		}
		if strings.Contains(trimmed, "gh release create") && !strings.Contains(trimmed, "--verify-tag") {
			t.Fatalf("gh release create must use --verify-tag to avoid auto-creating tags: %s", trimmed)
		}
	}
}

func TestReleaseWorkflow_ResolvesOnlySupportedTags(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is required to exercise the GitHub Actions run steps")
	}
	content, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Env  map[string]string
		Jobs map[string]struct {
			Steps []struct{ Name, ID, Run string }
		}
	}
	if err := yaml.Unmarshal(content, &workflow); err != nil {
		t.Fatal(err)
	}
	var preflight, resolve string
	for _, step := range workflow.Jobs["resolve"].Steps {
		if step.Name == "Validate selected tag before checkout" {
			preflight = step.Run
		}
		if step.ID == "resolve" {
			resolve = step.Run
		}
	}
	if preflight == "" || resolve == "" {
		t.Fatal("could not find release preflight and resolve scripts")
	}

	// Stub external commands so neither repository tags nor remote state can change.
	const commands = `
git() {
  case "$1" in
    fetch|cat-file) ;;
    rev-parse)
      if [[ "${3:-}" == 'refs/tags/v0.1.0^{commit}' ]]; then
        printf '%s\n' 6060606060606060606060606060606060606060
      else
        printf '%s\n' 6050605060506050605060506050605060506050
      fi ;;
    tag) printf '%s\n' "$FIXTURE_TAGS" ;;
    log) printf '%s\n' "${*: -2:1}" ;;
    show) printf '%s\n' 2026-12-15T00:00:00Z ;;
    *) return 97 ;;
  esac
}
go() {
  case "$3" in
    validate-tag) ;;
    validate-breaking-markers)
      actual_history="$(cat)"
      if [[ -n "$FIXTURE_HISTORY" && "$actual_history" != "$FIXTURE_HISTORY" ]]; then
        echo "wrong history interval" >&2
        return 99
      fi
      if [[ "$FIXTURE_BREAKING" == yes ]]; then
        echo "major releases are disabled" >&2
        return 1
      fi ;;
    next-version) cat >/dev/null; printf '%s\n' "$FIXTURE_POLICY_OUTPUT" ;;
    *) return 98 ;;
  esac
}
`
	tests := []struct {
		name, stage, event, refType, tag, tags, policyOutput, wantTag, wantError string
		history, breaking                                                        string
	}{
		{name: "initial release ignores non-versioned tag", tags: "personalwiki-v0-snapshot", wantTag: "v0.0.1"},
		{name: "release from policy output", tags: "v0.1.0", policyOutput: "release v0.2.0", wantTag: "v0.2.0"},
		{name: "manual backfill", event: "workflow_dispatch", refType: "branch", tag: "v0.2.0", wantTag: "v0.2.0", tags: "v0.3.0\nv0.2.0\nv0.1.1\nv0.1.0", history: "6060606060606060606060606060606060606060..6050605060506050605060506050605060506050"},
		{name: "first tag push scans to the root", refType: "tag", tag: "v0.0.1", wantTag: "v0.0.1", tags: "v0.0.1", history: "6050605060506050605060506050605060506050"},
		{name: "tag over breaking history behind clean merge", refType: "tag", tag: "v0.2.0", tags: "v0.2.0\nv0.1.0", history: "6060606060606060606060606060606060606060..6050605060506050605060506050605060506050", breaking: "yes", wantError: "major releases are disabled"},
		{name: "major tag push preflight", stage: "preflight", refType: "tag", tag: "v1.0.0", wantError: "Only strict v0.Y.Z"},
		{name: "major dispatch preflight", stage: "preflight", event: "workflow_dispatch", tag: "v1.0.0", wantError: "Only strict v0.Y.Z"},
		{name: "major dispatch resolver", stage: "resolve", event: "workflow_dispatch", tag: "v1.0.0", wantError: "Only strict v0.Y.Z"},
		{name: "historical major forbids bootstrap", tags: "v1.0.0", wantError: "Historical tag v1.0.0"},
		{name: "historical major forbids a v0 fallback", tags: "v1.0.0\nv0.1.0", wantError: "Historical tag v1.0.0"},
		{name: "major policy output", tags: "v0.1.0", policyOutput: "release v1.0.0", wantError: "Only strict v0.Y.Z"},
		{name: "multiline policy output", tags: "v0.1.0", policyOutput: "release v0.2.0\npublish_container=true", wantError: "Only strict v0.Y.Z"},
		{name: "bare tag is invalid policy output", tags: "v0.1.0", policyOutput: "v0.2.0", wantError: "Unexpected release policy output"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script := commands
			if tt.stage != "resolve" {
				script += "(\n" + preflight + "\n) || exit $?\n"
			}
			if tt.stage != "preflight" {
				script += resolve
			}
			outputs := filepath.Join(t.TempDir(), "outputs")
			event, refType := tt.event, tt.refType
			if event == "" {
				event = "push"
			}
			if refType == "" {
				refType = "branch"
			}
			cmd := exec.Command(bash, "-c", script)
			cmd.Env = append(os.Environ(),
				"V0_TAG_PATTERN="+workflow.Env["V0_TAG_PATTERN"], "GITHUB_OUTPUT="+outputs,
				"GITHUB_REPOSITORY=example/repo", "GH_TOKEN=placeholder", "EVENT_SHA=placeholder",
				"EVENT_NAME="+event, "REF_TYPE="+refType, "REF_NAME="+tt.tag, "DISPATCH_TAG="+tt.tag,
				"DISPATCH_PUBLISH_GITHUB_RELEASE=false", "DISPATCH_PUBLISH_CONTAINER=false",
				"FIXTURE_TAGS="+tt.tags, "FIXTURE_POLICY_OUTPUT="+tt.policyOutput,
				"FIXTURE_HISTORY="+tt.history, "FIXTURE_BREAKING="+tt.breaking,
			)
			log, err := cmd.CombinedOutput()
			if tt.wantError != "" {
				if err == nil || !strings.Contains(string(log), tt.wantError) {
					t.Fatalf("workflow returned %v with output %q, want %q", err, log, tt.wantError)
				}
				if _, err := os.Stat(outputs); !os.IsNotExist(err) {
					t.Fatalf("rejected tag wrote workflow outputs: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("workflow returned %v with output %q", err, log)
			}
			values, err := os.ReadFile(outputs)
			if err != nil || !strings.Contains(string(values), "\ntag="+tt.wantTag+"\n") {
				t.Fatalf("workflow outputs = %q, %v, want tag %q", values, err, tt.wantTag)
			}
			if (tt.event == "workflow_dispatch" || tt.refType == "tag") && !strings.Contains(string(values), "\nsource_ref=6050605060506050605060506050605060506050\n") {
				t.Fatalf("workflow outputs = %q, want source pinned to the validated revision", values)
			}
		})
	}
}

func jobBlock(t *testing.T, text, start, end string) string {
	t.Helper()
	startIndex := strings.Index(text, start)
	if startIndex < 0 {
		t.Fatalf("could not locate job block %q..%q", start, end)
	}
	endOffset := strings.Index(text[startIndex+len(start):], end)
	if endOffset < 0 {
		t.Fatalf("could not locate job block %q..%q", start, end)
	}
	endIndex := startIndex + len(start) + endOffset
	return text[startIndex:endIndex]
}

func assertBefore(t *testing.T, text, first, second string) {
	t.Helper()
	firstIndex := strings.Index(text, first)
	secondIndex := strings.Index(text, second)
	if firstIndex < 0 || secondIndex < 0 || firstIndex >= secondIndex {
		t.Fatalf("expected %q before %q", first, second)
	}
}
