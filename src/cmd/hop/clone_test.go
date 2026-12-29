package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestCloneStateAlreadyCloned(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "myrepo")
	if err := os.MkdirAll(filepath.Join(path, ".git"), 0o755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	got, err := cloneState(path)
	if err != nil {
		t.Fatalf("cloneState: %v", err)
	}
	if got != stateAlreadyCloned {
		t.Fatalf("expected stateAlreadyCloned, got %v", got)
	}
}

func TestCloneStateMissing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nope")
	got, err := cloneState(path)
	if err != nil {
		t.Fatalf("cloneState: %v", err)
	}
	if got != stateMissing {
		t.Fatalf("expected stateMissing, got %v", got)
	}
}

func TestCloneStatePathExistsNotGit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plainfile")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	got, err := cloneState(path)
	if err != nil {
		t.Fatalf("cloneState: %v", err)
	}
	if got != statePathExistsNotGit {
		t.Fatalf("expected statePathExistsNotGit, got %v", got)
	}
}

func TestLooksLikeURL(t *testing.T) {
	cases := map[string]bool{
		"git@github.com:sahil87/hop.git": true,
		"https://github.com/sahil87/hop": true,
		"ssh://git@host/repo.git":        true,
		"file:///tmp/foo":                true,
		"hop":                            false,
		"some-name":                      false,
		"weird:colon-in-name":            false, // no @ — treated as name
		"weird@host":                     false, // no : — treated as name
	}
	for in, want := range cases {
		if got := looksLikeURL(in); got != want {
			t.Errorf("looksLikeURL(%q) = %v, want %v", in, got, want)
		}
	}
}

// TestCloneURLMissingGroupErrors verifies the typo-catching contract is
// preserved (R6 / Assumption 9): against a PRE-EXISTING config, a typo'd
// --group still errors via findGroup==nil. EnsureGroup runs only on a freshly
// auto-created skeleton, so it does NOT fire here (the config already exists).
func TestCloneURLMissingGroupErrors(t *testing.T) {
	yaml := `repos:
  default:
    - git@github.com:sahil87/hop.git
`
	configPath := writeReposFixture(t, yaml)

	_, stderr, err := runArgs(t, "clone", "--group", "nonexistent", "git@github.com:foo/bar.git")
	if err == nil {
		t.Fatalf("expected error for missing group")
	}
	if !strings.Contains(stderr.String(), "no 'nonexistent' group") {
		t.Fatalf("expected missing-group message, got %q", stderr.String())
	}
	// The typo'd group must NOT have been created on the existing config.
	if strings.Contains(stderr.String(), "created:") {
		t.Errorf("auto-init fired on a pre-existing config; stderr=%q", stderr.String())
	}
	contents, _ := os.ReadFile(configPath)
	if strings.Contains(string(contents), "nonexistent") {
		t.Errorf("typo'd group was created on existing config; got:\n%s", contents)
	}
}

// TestCloneURLFreshEnvAutoInitsDefaultGroup verifies that `hop clone <url>` on a
// fresh machine (no config) auto-creates the config, ensures the default group
// exists, clones the repo, and registers the URL (R6). Uses a local bare repo to
// avoid the network.
func TestCloneURLFreshEnvAutoInitsDefaultGroup(t *testing.T) {
	clearConfigEnv(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	configPath := filepath.Join(home, ".config", "hop", "hop.yaml")

	url, _ := initBareRepo(t, t.TempDir())

	_, stderr, err := runArgs(t, "clone", url)
	if err != nil {
		t.Fatalf("clone <url> (fresh env): %v\nstderr: %s", err, stderr.String())
	}
	got := stderr.String()
	if !strings.Contains(got, "created: "+configPath) {
		t.Errorf("missing created: announcement; stderr=%q", got)
	}
	// The default group exists and the URL is registered under it.
	urls := readYAMLURLs(t, configPath, "default")
	found := false
	for _, u := range urls {
		if u == url {
			found = true
		}
	}
	if !found {
		t.Errorf("URL %q not registered under default; got %v", url, urls)
	}
}

// TestCloneURLFreshEnvCreatesNamedGroup verifies that `--group <name>` on a fresh
// machine creates that group (not just default) and registers the URL there (R6).
func TestCloneURLFreshEnvCreatesNamedGroup(t *testing.T) {
	clearConfigEnv(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	configPath := filepath.Join(home, ".config", "hop", "hop.yaml")

	url, _ := initBareRepo(t, t.TempDir())

	_, stderr, err := runArgs(t, "clone", "--group", "vendor", url)
	if err != nil {
		t.Fatalf("clone --group vendor (fresh env): %v\nstderr: %s", err, stderr.String())
	}
	got := stderr.String()
	if !strings.Contains(got, "created: "+configPath) {
		t.Errorf("missing created: announcement; stderr=%q", got)
	}
	// The vendor group was created and the URL registered there.
	urls := readYAMLURLs(t, configPath, "vendor")
	if len(urls) != 1 || urls[0] != url {
		t.Errorf("expected vendor.urls = [%s], got %v", url, urls)
	}
}

// TestCloneURLFreshEnvNoAddStillCreatesConfig pins the intentional interaction
// between --no-add and fresh-env auto-init: --no-add suppresses the URL
// write-back, NOT the config file's creation. The skeleton + target group are
// still needed for path resolution (findGroup / resolveAdHocPath), so the file
// is created and announced even though nothing is registered into it. This is a
// deliberate behavior (R6 does not carve out --no-add); the test exists to keep
// it from changing silently.
func TestCloneURLFreshEnvNoAddStillCreatesConfig(t *testing.T) {
	clearConfigEnv(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	configPath := filepath.Join(home, ".config", "hop", "hop.yaml")

	url, _ := initBareRepo(t, t.TempDir())

	_, stderr, err := runArgs(t, "clone", "--no-add", url)
	if err != nil {
		t.Fatalf("clone --no-add <url> (fresh env): %v\nstderr: %s", err, stderr.String())
	}
	// The config file is still created and announced.
	if got := stderr.String(); !strings.Contains(got, "created: "+configPath) {
		t.Errorf("missing created: announcement; stderr=%q", got)
	}
	if _, statErr := os.Stat(configPath); statErr != nil {
		t.Fatalf("expected config created at %s: %v", configPath, statErr)
	}
	// But --no-add means the URL is NOT registered: default exists (ensured) yet empty.
	urls := readYAMLURLs(t, configPath, "default")
	if len(urls) != 0 {
		t.Errorf("expected default empty (--no-add suppresses write-back), got %v", urls)
	}
}

// TestCloneURLInvalidGroupRejectedBeforeWrite verifies that an invalid --group
// value is rejected as a usage error (exit 2) BEFORE any filesystem mutation.
// Without the up-front schema check, a fresh-machine clone would EnsureSkeleton
// + EnsureGroup the invalid key, then config.Load would reject it — leaving a
// newly-created but unparseable hop.yaml behind. The key correctness property
// asserted here: NO config file is created when the group name is invalid.
func TestCloneURLInvalidGroupRejectedBeforeWrite(t *testing.T) {
	clearConfigEnv(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	configPath := filepath.Join(home, ".config", "hop", "hop.yaml")

	// A plausible-but-invalid group name (uppercase + space — fails ^[a-z][a-z0-9_-]*$).
	_, _, err := runArgs(t, "clone", "--group", "My Group", "file:///tmp/does-not-matter.git")
	if err == nil {
		t.Fatal("expected error for invalid --group, got nil")
	}
	var withCode *errExitCode
	if !errors.As(err, &withCode) {
		t.Fatalf("expected *errExitCode, got %T: %v", err, err)
	}
	if withCode.code != 2 {
		t.Errorf("expected exit code 2, got %d", withCode.code)
	}
	if !strings.Contains(withCode.msg, "invalid --group 'My Group'") {
		t.Errorf("message should name the invalid group; got %q", withCode.msg)
	}
	// The crucial invariant: no config file was created (no corruption left behind).
	if _, statErr := os.Stat(configPath); !os.IsNotExist(statErr) {
		t.Errorf("expected NO config created on invalid --group, but %s exists (statErr=%v)", configPath, statErr)
	}
}

// initBareRepo creates a bare git repo at <dir>/source.git and returns its
// file:// URL. Skips the test if `git` is not on PATH.
func initBareRepo(t *testing.T, dir string) (url, srcPath string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	srcPath = filepath.Join(dir, "source.git")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// Pin the bare repo's default branch to "main" with `-b main` so its
	// symbolic HEAD deterministically matches the "main" branch the
	// *WithCommit helpers push. Without this, the bare HEAD inherits the
	// ambient `init.defaultBranch` (e.g. "master" on a stock GitHub Actions
	// runner), leaving HEAD pointing at a ref that was never pushed —
	// downstream clones then check out nothing and pull/sync tests fail in CI
	// even though they pass on machines configured with `init.defaultBranch=main`.
	cmd := exec.CommandContext(ctx, "git", "init", "--bare", "-b", "main", srcPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v\noutput: %s", err, out)
	}
	url = "file://" + srcPath
	return url, srcPath
}

// fixtureGroup configures hop.yaml with a single group, ad-hoc-clone friendly:
// dir is a temp directory the test owns. Returns hop.yaml path and the dir.
func fixtureGroup(t *testing.T, group string, dir bool) (configPath, groupDir string) {
	t.Helper()
	groupDir = t.TempDir()
	var yaml string
	if dir {
		yaml = "repos:\n  " + group + ":\n    dir: " + groupDir + "\n    urls: []\n"
	} else {
		yaml = "config:\n  code_root: " + groupDir + "\nrepos:\n  " + group + ": []\n"
	}
	configPath = writeReposFixture(t, yaml)
	return configPath, groupDir
}

// readYAMLURLs returns the URL list for the given group at path. Supports both
// flat-list and map-shaped groups.
func readYAMLURLs(t *testing.T, path, group string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if len(root.Content) == 0 {
		return nil
	}
	top := root.Content[0]
	for i := 0; i+1 < len(top.Content); i += 2 {
		if top.Content[i].Value == "repos" {
			repos := top.Content[i+1]
			for j := 0; j+1 < len(repos.Content); j += 2 {
				if repos.Content[j].Value != group {
					continue
				}
				body := repos.Content[j+1]
				if body.Kind == yaml.SequenceNode {
					var out []string
					for _, c := range body.Content {
						out = append(out, c.Value)
					}
					return out
				}
				if body.Kind == yaml.MappingNode {
					for k := 0; k+1 < len(body.Content); k += 2 {
						if body.Content[k].Value == "urls" {
							v := body.Content[k+1]
							var out []string
							for _, c := range v.Content {
								out = append(out, c.Value)
							}
							return out
						}
					}
				}
			}
		}
	}
	return nil
}

func TestCloneURLAdHocHappyPath(t *testing.T) {
	tmp := t.TempDir()
	url, _ := initBareRepo(t, tmp)
	configPath, groupDir := fixtureGroup(t, "default", true)

	stdout, stderr, err := runArgs(t, "clone", url)
	if err != nil {
		t.Fatalf("clone <url>: %v\nstderr: %s", err, stderr.String())
	}

	// stdout: the resolved path
	gotPath := strings.TrimSpace(stdout.String())
	wantPath := filepath.Join(groupDir, "source")
	if gotPath != wantPath {
		t.Fatalf("stdout = %q, want %q", gotPath, wantPath)
	}

	// On disk: the path exists and has .git
	if _, err := os.Stat(filepath.Join(wantPath, ".git")); err != nil {
		t.Fatalf("expected cloned repo at %s: %v", wantPath, err)
	}

	// hop.yaml: URL appended
	urls := readYAMLURLs(t, configPath, "default")
	found := false
	for _, u := range urls {
		if u == url {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("URL %q not found in default.urls; got %v", url, urls)
	}
}

func TestCloneURLNoAdd(t *testing.T) {
	tmp := t.TempDir()
	url, _ := initBareRepo(t, tmp)
	configPath, groupDir := fixtureGroup(t, "default", true)

	stdout, _, err := runArgs(t, "clone", "--no-add", url)
	if err != nil {
		t.Fatalf("clone --no-add: %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != filepath.Join(groupDir, "source") {
		t.Errorf("stdout = %q", got)
	}

	// hop.yaml NOT modified
	urls := readYAMLURLs(t, configPath, "default")
	if len(urls) != 0 {
		t.Errorf("expected hop.yaml unchanged, got urls = %v", urls)
	}
}

func TestCloneURLNoCD(t *testing.T) {
	tmp := t.TempDir()
	url, _ := initBareRepo(t, tmp)
	configPath, _ := fixtureGroup(t, "default", true)

	stdout, _, err := runArgs(t, "clone", "--no-cd", url)
	if err != nil {
		t.Fatalf("clone --no-cd: %v", err)
	}
	if got := strings.TrimSpace(stdout.String()); got != "" {
		t.Errorf("expected empty stdout, got %q", got)
	}

	// hop.yaml IS updated
	urls := readYAMLURLs(t, configPath, "default")
	if len(urls) != 1 || urls[0] != url {
		t.Errorf("expected default.urls = [%s], got %v", url, urls)
	}
}

func TestCloneURLNameOverride(t *testing.T) {
	tmp := t.TempDir()
	url, _ := initBareRepo(t, tmp)
	_, groupDir := fixtureGroup(t, "default", true)

	stdout, _, err := runArgs(t, "clone", "--name", "my-fork", url)
	if err != nil {
		t.Fatalf("clone --name: %v", err)
	}
	wantPath := filepath.Join(groupDir, "my-fork")
	if got := strings.TrimSpace(stdout.String()); got != wantPath {
		t.Errorf("stdout = %q, want %q", got, wantPath)
	}
	if _, err := os.Stat(filepath.Join(wantPath, ".git")); err != nil {
		t.Errorf("expected cloned repo at %s: %v", wantPath, err)
	}
}

func TestCloneURLGroupOverride(t *testing.T) {
	tmp := t.TempDir()
	url, _ := initBareRepo(t, tmp)
	vendorDir := t.TempDir()
	yaml := "repos:\n  default: []\n  vendor:\n    dir: " + vendorDir + "\n    urls: []\n"
	configPath := writeReposFixture(t, yaml)

	stdout, _, err := runArgs(t, "clone", "--group", "vendor", url)
	if err != nil {
		t.Fatalf("clone --group vendor: %v", err)
	}
	wantPath := filepath.Join(vendorDir, "source")
	if got := strings.TrimSpace(stdout.String()); got != wantPath {
		t.Errorf("stdout = %q, want %q", got, wantPath)
	}

	// URL appended to vendor.urls, not default
	vendorURLs := readYAMLURLs(t, configPath, "vendor")
	if len(vendorURLs) != 1 || vendorURLs[0] != url {
		t.Errorf("expected vendor.urls = [%s], got %v", url, vendorURLs)
	}
	defaultURLs := readYAMLURLs(t, configPath, "default")
	if len(defaultURLs) != 0 {
		t.Errorf("expected default.urls empty, got %v", defaultURLs)
	}
}

func TestCloneURLAlreadyCloned(t *testing.T) {
	tmp := t.TempDir()
	url, _ := initBareRepo(t, tmp)
	configPath, groupDir := fixtureGroup(t, "default", true)

	// Pre-create the target with a .git dir.
	target := filepath.Join(groupDir, "source")
	if err := os.MkdirAll(filepath.Join(target, ".git"), 0o755); err != nil {
		t.Fatalf("setup: %v", err)
	}

	stdout, stderr, err := runArgs(t, "clone", url)
	if err != nil {
		t.Fatalf("clone (already cloned): %v", err)
	}
	if !strings.Contains(stderr.String(), "skip: already cloned at "+target) {
		t.Errorf("expected skip message, got stderr: %s", stderr.String())
	}
	// stdout still prints the path.
	if got := strings.TrimSpace(stdout.String()); got != target {
		t.Errorf("stdout = %q, want %q", got, target)
	}
	// URL still appended (registers existing checkout).
	urls := readYAMLURLs(t, configPath, "default")
	if len(urls) != 1 || urls[0] != url {
		t.Errorf("expected default.urls = [%s], got %v", url, urls)
	}
}

func TestCloneURLDuplicateInGroup(t *testing.T) {
	tmp := t.TempDir()
	url, _ := initBareRepo(t, tmp)
	groupDir := t.TempDir()

	// Pre-populate hop.yaml with the URL already in default.
	yaml := "repos:\n  default:\n    dir: " + groupDir + "\n    urls:\n      - " + url + "\n"
	configPath := writeReposFixture(t, yaml)

	// Pre-clone the target so we hit stateAlreadyCloned (which is the path
	// where the duplicate-URL skip is observable).
	target := filepath.Join(groupDir, "source")
	if err := os.MkdirAll(filepath.Join(target, ".git"), 0o755); err != nil {
		t.Fatalf("setup: %v", err)
	}

	_, stderr, err := runArgs(t, "clone", url)
	if err != nil {
		t.Fatalf("clone (duplicate): %v\nstderr: %s", err, stderr.String())
	}
	if !strings.Contains(stderr.String(), "already registered in 'default'") {
		t.Errorf("expected duplicate-registered message, got: %s", stderr.String())
	}

	// hop.yaml still has only one entry — no duplicate appended.
	urls := readYAMLURLs(t, configPath, "default")
	if len(urls) != 1 {
		t.Errorf("expected 1 url, got %d: %v", len(urls), urls)
	}
}

func TestCloneURLPathConflict(t *testing.T) {
	tmp := t.TempDir()
	url, _ := initBareRepo(t, tmp)
	configPath, groupDir := fixtureGroup(t, "default", true)

	// Pre-create a non-git directory at the target.
	target := filepath.Join(groupDir, "source")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	// Drop a regular file inside so the dir is not empty (not strictly required).
	if err := os.WriteFile(filepath.Join(target, "README"), []byte("hi"), 0o644); err != nil {
		t.Fatalf("setup: %v", err)
	}

	_, stderr, err := runArgs(t, "clone", url)
	if err == nil {
		t.Fatal("expected error for path-exists-not-git")
	}
	if !strings.Contains(stderr.String(), "exists but is not a git repo") {
		t.Errorf("expected path-conflict message, got: %s", stderr.String())
	}

	// hop.yaml unchanged.
	urls := readYAMLURLs(t, configPath, "default")
	if len(urls) != 0 {
		t.Errorf("expected default.urls empty, got %v", urls)
	}
}

// initNamedBareRepo creates a local bare git repo at <dir>/<name>.git and
// returns its file:// URL so clone tests can exercise real git clones without
// network access.
func initNamedBareRepo(t *testing.T, dir, name string) string {
	t.Helper()
	srcPath := filepath.Join(dir, name+".git")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "init", "--bare", "-b", "main", srcPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare %s: %v\noutput: %s", name, err, out)
	}
	return "file://" + srcPath
}

func TestCloneGroupMixedMissingAndCloned(t *testing.T) {
	bareDir := t.TempDir()
	uAlpha := initNamedBareRepo(t, bareDir, "alpha")
	uBeta := initNamedBareRepo(t, bareDir, "beta")
	uGamma := initNamedBareRepo(t, bareDir, "gamma")
	uOther := initNamedBareRepo(t, bareDir, "other-repo")

	shllaiDir := t.TempDir()
	otherDir := t.TempDir()

	// Pre-clone alpha so the group has a mix of cloned and missing repos.
	if err := os.MkdirAll(filepath.Join(shllaiDir, "alpha", ".git"), 0o755); err != nil {
		t.Fatalf("setup alpha: %v", err)
	}

	yaml := "repos:\n" +
		"  shllai:\n" +
		"    dir: " + shllaiDir + "\n" +
		"    urls:\n" +
		"      - " + uAlpha + "\n" +
		"      - " + uBeta + "\n" +
		"      - " + uGamma + "\n" +
		"  other:\n" +
		"    dir: " + otherDir + "\n" +
		"    urls:\n" +
		"      - " + uOther + "\n"
	writeReposFixture(t, yaml)

	// No TTY + WT_CD_FILE set: batch must succeed with no TTY, print nothing
	// to stdout, and never write WT_CD_FILE.
	withIsTTY(t, false)
	cdFile := filepath.Join(t.TempDir(), "cd-target")
	t.Setenv("WT_CD_FILE", cdFile)

	stdout, stderr, err := runArgs(t, "clone", "shllai")
	if err != nil {
		t.Fatalf("clone shllai: %v\nstderr: %s", err, stderr.String())
	}
	if stdout.String() != "" {
		t.Errorf("expected empty stdout for group batch, got %q", stdout.String())
	}
	if _, statErr := os.Stat(cdFile); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("expected WT_CD_FILE untouched by batch clone, stat err = %v", statErr)
	}
	gotErr := stderr.String()
	if !strings.Contains(gotErr, "skip: already cloned at "+filepath.Join(shllaiDir, "alpha")) {
		t.Errorf("expected skip line for alpha, got:\n%s", gotErr)
	}
	if !strings.Contains(gotErr, "summary: cloned=2 skipped=1 failed=0") {
		t.Errorf("expected summary cloned=2 skipped=1 failed=0, got:\n%s", gotErr)
	}
	for _, name := range []string{"beta", "gamma"} {
		if _, err := os.Stat(filepath.Join(shllaiDir, name, ".git")); err != nil {
			t.Errorf("expected %s cloned: %v", name, err)
		}
	}
	// Repo in `other` group must NOT have been cloned.
	if _, err := os.Stat(filepath.Join(otherDir, "other-repo")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected other-repo untouched, stat err = %v", err)
	}
}

func TestCloneGroupEmpty(t *testing.T) {
	yaml := "repos:\n  empty_flat: []\n  empty_map:\n    dir: " + t.TempDir() + "\n    urls:\n"
	writeReposFixture(t, yaml)
	withIsTTY(t, false)

	for _, g := range []string{"empty_flat", "empty_map"} {
		stdout, stderr, err := runArgs(t, "clone", g)
		if err != nil {
			t.Fatalf("clone %s: %v\nstderr: %s", g, err, stderr.String())
		}
		if stdout.String() != "" {
			t.Errorf("clone %s: expected empty stdout, got %q", g, stdout.String())
		}
		if !strings.Contains(stderr.String(), "summary: cloned=0 skipped=0 failed=0") {
			t.Errorf("clone %s: expected zero summary, got:\n%s", g, stderr.String())
		}
	}
}

func TestCloneGroupContinuesAfterMiddleFailure(t *testing.T) {
	bareDir := t.TempDir()
	uFirst := initNamedBareRepo(t, bareDir, "first")
	uMiddle := initNamedBareRepo(t, bareDir, "middle")
	uLast := initNamedBareRepo(t, bareDir, "last")

	groupDir := t.TempDir()
	// Pre-create a non-git directory at middle so it fails with path conflict.
	if err := os.MkdirAll(filepath.Join(groupDir, "middle"), 0o755); err != nil {
		t.Fatalf("setup middle: %v", err)
	}

	yaml := "repos:\n" +
		"  shllai:\n" +
		"    dir: " + groupDir + "\n" +
		"    urls:\n" +
		"      - " + uFirst + "\n" +
		"      - " + uMiddle + "\n" +
		"      - " + uLast + "\n"
	writeReposFixture(t, yaml)
	withIsTTY(t, false)

	stdout, stderr, err := runArgs(t, "clone", "shllai")
	if !errors.Is(err, errSilent) {
		t.Fatalf("expected errSilent (exit 1) when one repo fails, got %v", err)
	}
	if stdout.String() != "" {
		t.Errorf("expected empty stdout, got %q", stdout.String())
	}
	gotErr := stderr.String()
	if !strings.Contains(gotErr, "exists but is not a git repo") {
		t.Errorf("expected non-git conflict message, got:\n%s", gotErr)
	}
	if !strings.Contains(gotErr, "summary: cloned=2 skipped=0 failed=1") {
		t.Errorf("expected summary cloned=2 skipped=0 failed=1, got:\n%s", gotErr)
	}
	for _, name := range []string{"first", "last"} {
		if _, err := os.Stat(filepath.Join(groupDir, name, ".git")); err != nil {
			t.Errorf("expected %s cloned despite middle failure: %v", name, err)
		}
	}
}

func TestCloneGroupPrecedenceOverRepoNameAndSubstring(t *testing.T) {
	bareDir := t.TempDir()
	uFoo := initNamedBareRepo(t, bareDir, "foo")
	uBar := initNamedBareRepo(t, bareDir, "bar")
	uAlpha := initNamedBareRepo(t, bareDir, "alpha")
	uAlphaTool := initNamedBareRepo(t, bareDir, "alpha-tool")

	alphaGroupDir := t.TempDir()
	otherGroupDir := t.TempDir()

	yaml := "repos:\n" +
		"  alpha:\n" +
		"    dir: " + alphaGroupDir + "\n" +
		"    urls:\n" +
		"      - " + uFoo + "\n" +
		"      - " + uBar + "\n" +
		"  other:\n" +
		"    dir: " + otherGroupDir + "\n" +
		"    urls:\n" +
		"      - " + uAlpha + "\n" +
		"      - " + uAlphaTool + "\n"
	writeReposFixture(t, yaml)
	withIsTTY(t, false)

	stdout, stderr, err := runArgs(t, "clone", "alpha")
	if err != nil {
		t.Fatalf("clone alpha: %v\nstderr: %s", err, stderr.String())
	}
	if stdout.String() != "" {
		t.Errorf("expected empty stdout, got %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "summary: cloned=2 skipped=0 failed=0") {
		t.Errorf("expected group batch summary, got:\n%s", stderr.String())
	}
	for _, name := range []string{"foo", "bar"} {
		if _, err := os.Stat(filepath.Join(alphaGroupDir, name, ".git")); err != nil {
			t.Errorf("expected group member %s cloned: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(otherGroupDir, "alpha")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected repo named 'alpha' in other group NOT cloned when group 'alpha' wins")
	}
}

func TestCloneGroupCaseSensitive(t *testing.T) {
	bareDir := t.TempDir()
	uGroupRepo := initNamedBareRepo(t, bareDir, "member")
	uCaseRepo := initNamedBareRepo(t, bareDir, "SHLLAI-app")

	groupDir := t.TempDir()
	otherDir := t.TempDir()

	yaml := "repos:\n" +
		"  shllai:\n" +
		"    dir: " + groupDir + "\n" +
		"    urls:\n" +
		"      - " + uGroupRepo + "\n" +
		"  other:\n" +
		"    dir: " + otherDir + "\n" +
		"    urls:\n" +
		"      - " + uCaseRepo + "\n"
	writeReposFixture(t, yaml)
	withIsTTY(t, false)

	// "SHLLAI" must NOT match lowercase group "shllai"; it falls through to
	// single-repo matching and clones SHLLAI-app.
	_, stderr, err := runArgs(t, "clone", "SHLLAI")
	if err != nil {
		t.Fatalf("clone SHLLAI: %v\nstderr: %s", err, stderr.String())
	}
	if strings.Contains(stderr.String(), "summary:") {
		t.Errorf("expected single-repo clone (no batch summary), got:\n%s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(otherDir, "SHLLAI-app", ".git")); err != nil {
		t.Errorf("expected SHLLAI-app cloned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(groupDir, "member")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected shllai group member NOT cloned on case mismatch")
	}
}

func TestCloneExactRepoNameWinsNoTTY(t *testing.T) {
	bareDir := t.TempDir()
	uHexokit := initNamedBareRepo(t, bareDir, "hexokit")
	uWebsite := initNamedBareRepo(t, bareDir, "hexokit-website")
	groupDir := t.TempDir()

	yaml := "repos:\n" +
		"  default:\n" +
		"    dir: " + groupDir + "\n" +
		"    urls:\n" +
		"      - " + uHexokit + "\n" +
		"      - " + uWebsite + "\n"
	writeReposFixture(t, yaml)
	withIsTTY(t, false)

	stdout, stderr, err := runArgs(t, "clone", "hexokit")
	if err != nil {
		t.Fatalf("clone hexokit: %v\nstderr: %s", err, stderr.String())
	}
	if stdout.String() != "" {
		t.Errorf("expected empty stdout, got %q", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(groupDir, "hexokit", ".git")); err != nil {
		t.Errorf("expected hexokit cloned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(groupDir, "hexokit-website")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected hexokit-website NOT cloned")
	}
}

func TestCloneGroupFlagRejectedOnNonURL(t *testing.T) {
	yaml := "repos:\n  shllai:\n    dir: " + t.TempDir() + "\n    urls:\n      - git@github.com:shllai/hop.git\n"
	writeReposFixture(t, yaml)
	withIsTTY(t, false)

	cases := []struct {
		name string
		args []string
	}{
		{"bare with --group", []string{"clone", "--group", "shllai"}},
		{"explicit --group default without URL", []string{"clone", "--group", "default"}},
		{"name/group positional with --group", []string{"clone", "--group", "shllai", "hop"}},
		{"--all with --group", []string{"clone", "--all", "--group", "shllai"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runArgs(t, tc.args...)
			var withCode *errExitCode
			if !errors.As(err, &withCode) {
				t.Fatalf("expected *errExitCode, got %T: %v", err, err)
			}
			if withCode.code != 2 {
				t.Errorf("exit code = %d, want 2", withCode.code)
			}
			if !strings.Contains(withCode.msg, "hop clone <group>") {
				t.Errorf("expected hint mentioning 'hop clone <group>', got %q", withCode.msg)
			}
		})
	}
}

func TestCloneAllUnchanged(t *testing.T) {
	bareDir := t.TempDir()
	uOne := initNamedBareRepo(t, bareDir, "one")
	uTwo := initNamedBareRepo(t, bareDir, "two")
	dirA := t.TempDir()
	dirB := t.TempDir()

	if err := os.MkdirAll(filepath.Join(dirA, "one", ".git"), 0o755); err != nil {
		t.Fatalf("setup one: %v", err)
	}

	yaml := "repos:\n" +
		"  group_a:\n" +
		"    dir: " + dirA + "\n" +
		"    urls:\n" +
		"      - " + uOne + "\n" +
		"  group_b:\n" +
		"    dir: " + dirB + "\n" +
		"    urls:\n" +
		"      - " + uTwo + "\n"
	writeReposFixture(t, yaml)
	withIsTTY(t, false)

	stdout, stderr, err := runArgs(t, "clone", "--all")
	if err != nil {
		t.Fatalf("clone --all: %v\nstderr: %s", err, stderr.String())
	}
	if stdout.String() != "" {
		t.Errorf("expected empty stdout, got %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "summary: cloned=1 skipped=1 failed=0") {
		t.Errorf("expected summary cloned=1 skipped=1 failed=0, got:\n%s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dirB, "two", ".git")); err != nil {
		t.Errorf("expected two cloned: %v", err)
	}
}
