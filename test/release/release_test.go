// Package release tests the release pipeline: the version computation, the
// workflow that runs the checks before releasing, and the image tags. The
// tests need git and bash, and no network.
package release

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

const root = "../.."

// git runs git in dir with a fixed identity and no user configuration.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return run(t, dir, "git", args...)
}

func run(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	out, err := command(dir, name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func command(dir, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(context.Background(), name, args...) // #nosec G204 -- fixed test commands.
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	return cmd
}

// script returns the absolute path of a script in hack/.
func script(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join(root, "hack", name))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// newRepo returns a git repository on branch main.
func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "--quiet", "--initial-branch=main")
	return dir
}

func commit(t *testing.T, dir, message string) {
	t.Helper()
	git(t, dir, "commit", "--quiet", "--allow-empty", "--no-gpg-sign", "-m", message)
}

// Verifies: DIST-004
func TestNextVersion(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tag     string   // release tag on the first commit, if any
		commits []string // commits after it
		want    string
	}{
		{"first release with a feature", "", []string{"chore: bootstrap", "feat: gateway"}, "v0.1.0"},
		{"first release with fixes only", "", []string{"chore: bootstrap", "fix: typo"}, "v0.0.1"},
		{"fix", "v0.1.0", []string{"fix(proxy): close the stream"}, "v0.1.1"},
		{"other types", "v0.1.0", []string{"docs: readme", "refactor: rename", "ci: cache"}, "v0.1.1"},
		{"feature", "v0.1.0", []string{"fix: a", "feat(authn): b"}, "v0.2.0"},
		{"breaking change before 1.0.0", "v0.3.2", []string{"feat!: new config"}, "v0.4.0"},
		{"breaking change", "v1.2.3", []string{"refactor(config)!: rename keys"}, "v2.0.0"},
		{"breaking change in the body", "v1.2.3", []string{"fix: a\n\nBREAKING CHANGE: b"}, "v2.0.0"},
		{"not a feature type", "v1.2.3", []string{"feature: a", "docs: feat: b"}, "v1.2.4"},
		{"already released", "v1.2.3", nil, "v1.2.3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := newRepo(t)
			commit(t, dir, "chore: initial")
			if tc.tag != "" {
				git(t, dir, "tag", tc.tag)
			}
			for _, c := range tc.commits {
				commit(t, dir, c)
			}
			if got := run(t, dir, "bash", script(t, "next-version.sh")); got != tc.want {
				t.Errorf("next version = %s, want %s", got, tc.want)
			}
		})
	}
}

// Verifies: DIST-003
func TestRelease_OnlyTheTipOfMainIsReleased(t *testing.T) {
	origin := t.TempDir()
	git(t, origin, "init", "--quiet", "--bare", "--initial-branch=main")
	work := newRepo(t)
	commit(t, work, "feat: one")
	git(t, work, "remote", "add", "origin", origin)
	git(t, work, "push", "--quiet", "origin", "main")

	// Another commit lands on main while this one waits for its release.
	other := t.TempDir()
	git(t, other, "clone", "--quiet", origin, ".")
	commit(t, other, "fix: two")
	git(t, other, "push", "--quiet", "origin", "main")

	out := run(t, work, "bash", script(t, "release.sh"))
	if !strings.Contains(out, "nothing to do") || strings.Contains(out, "release: v") {
		t.Errorf("release of an older commit of main: got\n%s\nwant it to publish nothing", out)
	}
}

// Verifies: DIST-003
func TestWorkflow_ReleasesOnlyAfterEveryCheck(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var wf map[string]any
	if err := yaml.Unmarshal(data, &wf); err != nil {
		t.Fatal(err)
	}
	// YAML 1.1 reads the key `on` as the boolean true.
	on, _ := wf["on"].(map[string]any)
	if on == nil {
		on, _ = wf["true"].(map[string]any)
	}
	if _, ok := on["pull_request"]; !ok {
		t.Error("the workflow does not run on pull requests")
	}
	if got := asStrings(get(on, "push", "branches")); !slices.Equal(got, []string{"main"}) {
		t.Errorf("push branches = %v, want [main]", got)
	}
	if got := get(wf, "permissions", "contents"); got != "read" {
		t.Errorf("default contents permission = %v, want read", got)
	}

	jobs, _ := wf["jobs"].(map[string]any)
	if !runs(jobs["check"], "make check") {
		t.Error("job check does not run `make check`")
	}
	if !runs(jobs["image"], "make test-image PLATFORMS=${{ matrix.platform }}") {
		t.Error("job image does not run `make test-image` per platform")
	}
	var platforms []string
	for _, m := range asList(get(jobs["image"], "strategy", "matrix", "include")) {
		platforms = append(platforms, get(m, "platform").(string))
	}
	if !slices.Equal(platforms, []string{"linux/amd64", "linux/arm64"}) {
		t.Errorf("image platforms = %v", platforms)
	}

	release := jobs["release"]
	if got := asStrings(get(release, "needs")); !slices.Equal(got, []string{"check", "image"}) {
		t.Errorf("release needs %v, want [check image]", got)
	}
	if got := get(release, "if"); got != "github.event_name == 'push' && github.ref == 'refs/heads/main'" {
		t.Errorf("release runs if %v, want only on pushes to main", got)
	}
	if !runs(release, "hack/release.sh") {
		t.Error("job release does not run hack/release.sh")
	}
	if got := get(release, "concurrency", "cancel-in-progress"); got != false {
		t.Errorf("release cancel-in-progress = %v, want false", got)
	}
}

// Verifies: DIST-006
func TestImages_PushesBothPlatformsWithVersionAndLatest(t *testing.T) {
	out := run(t, root, "make", "--no-print-directory", "-n", "images", "PUSH=1", "LATEST=1", "VERSION=v1.2.3")
	for _, want := range []string{
		"--platform linux/amd64,linux/arm64",
		"-t ghcr.io/flogfr/bosun:v1.2.3",
		"-t ghcr.io/flogfr/bosun:latest",
		"--build-arg VERSION=v1.2.3",
		"--push",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("make images does not pass %q:\n%s", want, out)
		}
	}
}

// runs reports whether a job has a step that runs exactly cmd.
func runs(job any, cmd string) bool {
	for _, step := range asList(get(job, "steps")) {
		if s, _ := get(step, "run").(string); strings.TrimSpace(s) == cmd {
			return true
		}
	}
	return false
}

func get(v any, keys ...string) any {
	for _, k := range keys {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func asStrings(v any) []string {
	var s []string
	for _, e := range asList(v) {
		str, _ := e.(string)
		s = append(s, str)
	}
	return s
}
