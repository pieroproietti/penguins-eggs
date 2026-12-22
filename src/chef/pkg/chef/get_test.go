package chef

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeGitURL(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{
			input:    "https://github.com/pieroproietti/penguins-chef",
			expected: "github.com/pieroproietti/penguins-chef",
		},
		{
			input:    "https://github.com/pieroproietti/penguins-chef.git",
			expected: "github.com/pieroproietti/penguins-chef",
		},
		{
			input:    "https://github.com/pieroproietti/penguins-chef/",
			expected: "github.com/pieroproietti/penguins-chef",
		},
		{
			input:    "git@github.com:pieroproietti/penguins-chef.git",
			expected: "github.com/pieroproietti/penguins-chef",
		},
		{
			input:    "http://github.com/pieroproietti/penguins-chef",
			expected: "github.com/pieroproietti/penguins-chef",
		},
		{
			input:    "ssh://git@github.com/pieroproietti/penguins-chef.git",
			expected: "github.com/pieroproietti/penguins-chef",
		},
		{
			input:    "https://github.com/charliemartinez/penguins-chef",
			expected: "github.com/charliemartinez/penguins-chef",
		},
		{
			input:    "https://github.com/pieroproietti/penguins-chef#main",
			expected: "github.com/pieroproietti/penguins-chef",
		},
		{
			input:    "https://github.com/pieroproietti/penguins-chef.git#dev",
			expected: "github.com/pieroproietti/penguins-chef",
		},
	}

	for _, tt := range tests {
		got := normalizeGitURL(tt.input)
		if got != tt.expected {
			t.Errorf("normalizeGitURL(%q) = %q, expected %q", tt.input, got, tt.expected)
		}
	}

	// Verify equality of equivalents
	u1 := "https://github.com/pieroproietti/penguins-chef"
	u2 := "git@github.com:pieroproietti/penguins-chef.git"
	u3 := "https://github.com/charliemartinez/penguins-chef"

	if normalizeGitURL(u1) != normalizeGitURL(u2) {
		t.Errorf("expected %q and %q to normalize equally", u1, u2)
	}

	if normalizeGitURL(u1) == normalizeGitURL(u3) {
		t.Errorf("expected %q and %q to normalize differently", u1, u3)
	}
}

func TestGetGitOrigin(t *testing.T) {
	tempDir := t.TempDir()

	// 1. Non-existent dir or non-git dir
	if origin := getGitOrigin(tempDir); origin != "" {
		t.Errorf("expected empty origin for non-git dir, got %q", origin)
	}

	// 2. Git dir with .git/config
	gitDir := filepath.Join(tempDir, ".git")
	if err := os.MkdirAll(gitDir, 0755); err != nil {
		t.Fatalf("failed to create .git dir: %v", err)
	}

	configContent := `[core]
	repositoryformatversion = 0
	filemode = true
	bare = false
[remote "origin"]
	url = https://github.com/pieroproietti/penguins-chef.git
	fetch = +refs/heads/*:refs/remotes/origin/*
[branch "main"]
	remote = origin
	merge = refs/heads/main
`
	if err := os.WriteFile(filepath.Join(gitDir, "config"), []byte(configContent), 0644); err != nil {
		t.Fatalf("failed to write .git/config: %v", err)
	}

	origin := getGitOrigin(tempDir)
	expected := "https://github.com/pieroproietti/penguins-chef.git"
	if origin != expected {
		t.Errorf("getGitOrigin() = %q, expected %q", origin, expected)
	}
}

func TestGetGitBranch(t *testing.T) {
	tempDir := t.TempDir()

	// 1. Non-existent dir or non-git dir
	if branch := getGitBranch(tempDir); branch != "" {
		t.Errorf("expected empty branch for non-git dir, got %q", branch)
	}

	// 2. Git dir with .git/HEAD pointing to develop
	gitDir := filepath.Join(tempDir, ".git")
	if err := os.MkdirAll(gitDir, 0755); err != nil {
		t.Fatalf("failed to create .git dir: %v", err)
	}

	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/develop\n"), 0644); err != nil {
		t.Fatalf("failed to write .git/HEAD: %v", err)
	}

	branch := getGitBranch(tempDir)
	if branch != "develop" {
		t.Errorf("getGitBranch() = %q, expected 'develop'", branch)
	}
}

func TestGetChefRoot(t *testing.T) {
	root, err := GetChefRoot()
	if err != nil {
		t.Fatalf("GetChefRoot() returned error: %v", err)
	}
	if !strings.HasSuffix(root, ".chef") {
		t.Errorf("GetChefRoot() = %q, expected to end with '.chef'", root)
	}
}

func runTestGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestGetSparseCheckoutUpdateAndBranchSwitch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)

	// Build a local monorepo mimicking penguins-eggs (with files outside src/chef/recipes).
	upstream := filepath.Join(t.TempDir(), "penguins-eggs")
	if err := os.MkdirAll(upstream, 0755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, upstream, "init", "-b", "main")
	writeTestFile(t, filepath.Join(upstream, "Makefile"), "all:\n\techo build\n")
	writeTestFile(t, filepath.Join(upstream, "src/ovary/ovary.go"), "package ovary\n")
	writeTestFile(t, filepath.Join(upstream, "src/chef/recipes/base/base.yaml"), "version: 1\nname: base\nprofiles:\n  apt:\n    packages: [curl]\n")
	writeTestFile(t, filepath.Join(upstream, "src/chef/recipes/costumes/colibri/colibri.yaml"), "version: 1\nname: colibri\ninclude:\n  - ../../base/base.yaml\nprofiles:\n  apt:\n    packages: [xfce4-whiskermenu-plugin]\n")
	runTestGit(t, upstream, "add", ".")
	runTestGit(t, upstream, "commit", "-m", "initial monorepo")

	// Create a secondary branch with an extra recipe.
	runTestGit(t, upstream, "checkout", "-b", "feature")
	writeTestFile(t, filepath.Join(upstream, "src/chef/recipes/de/xfce4.yaml"), "version: 1\nname: xfce4\nprofiles:\n  apt:\n    packages: [xfce4]\n")
	runTestGit(t, upstream, "add", ".")
	runTestGit(t, upstream, "commit", "-m", "add xfce4 recipe on feature")
	runTestGit(t, upstream, "checkout", "main")

	upstreamURL := "file://" + upstream

	// 1. Initial clone via Get: only src/chef/recipes must be checked out.
	if err := Get(upstreamURL, ""); err != nil {
		t.Fatalf("Get initial clone failed: %v", err)
	}

	chefRoot := filepath.Join(tmpHome, ".chef")
	colibriPath := filepath.Join(chefRoot, "src/chef/recipes/costumes/colibri/colibri.yaml")
	if _, err := os.Stat(colibriPath); err != nil {
		t.Fatalf("expected sparse-checked-out recipe %s: %v", colibriPath, err)
	}
	for _, excluded := range []string{"Makefile", "src/ovary/ovary.go"} {
		p := filepath.Join(chefRoot, excluded)
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be excluded by sparse-checkout, stat err=%v", excluded, err)
		}
	}

	if got := ResolveRecipesDir(chefRoot); got != filepath.Join(chefRoot, "src/chef/recipes") {
		t.Fatalf("ResolveRecipesDir() = %q, want %q", got, filepath.Join(chefRoot, "src/chef/recipes"))
	}

	// 2. Push a new commit to main and verify Get("", "") pulls it cleanly.
	writeTestFile(t, filepath.Join(upstream, "src/chef/recipes/multimedia/vlc.yaml"), "version: 1\nname: vlc\nprofiles:\n  apt:\n    packages: [vlc]\n")
	writeTestFile(t, filepath.Join(upstream, "README.md"), "# Should stay excluded\n")
	runTestGit(t, upstream, "add", ".")
	runTestGit(t, upstream, "commit", "-m", "add vlc recipe")

	if err := Get("", ""); err != nil {
		t.Fatalf("Get pull update failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(chefRoot, "src/chef/recipes/multimedia/vlc.yaml")); err != nil {
		t.Fatalf("expected updated recipe vlc.yaml after pull: %v", err)
	}
	if _, err := os.Stat(filepath.Join(chefRoot, "README.md")); !os.IsNotExist(err) {
		t.Fatalf("expected README.md to remain excluded after pull")
	}

	// 3. Switch branch to "feature" on the shallow sparse clone.
	if err := Get("", "feature"); err != nil {
		t.Fatalf("Get branch switch failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(chefRoot, "src/chef/recipes/de/xfce4.yaml")); err != nil {
		t.Fatalf("expected feature branch recipe xfce4.yaml: %v", err)
	}
	if _, err := os.Stat(filepath.Join(chefRoot, "Makefile")); !os.IsNotExist(err) {
		t.Fatalf("expected Makefile to remain excluded on feature branch")
	}
}

func TestLegacyPenguinsChefDetectionAndCustomRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	// 1. Verify legacy pieroproietti/penguins-chef repo is flagged and ignored by ResolveRecipesDir.
	legacyDir := t.TempDir()
	writeTestFile(t, filepath.Join(legacyDir, ".git/config"), `[remote "origin"]
	url = https://github.com/pieroproietti/penguins-chef.git
`)
	writeTestFile(t, filepath.Join(legacyDir, "recipes/base/base.yaml"), "version: 1\nname: base\nprofiles:\n  debian:\n    packages: [curl]\n")

	if !IsLegacyRepo(legacyDir) {
		t.Fatal("expected IsLegacyRepo to detect pieroproietti/penguins-chef")
	}
	if got := ResolveRecipesDir(legacyDir); got != "" {
		t.Fatalf("expected ResolveRecipesDir to ignore legacy penguins-chef clone, got %q", got)
	}

	// 2. Verify custom standalone recipe repository (without src/chef/recipes) checks out recipes/.
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)

	customRepo := filepath.Join(t.TempDir(), "custom-recipes")
	if err := os.MkdirAll(customRepo, 0755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, customRepo, "init", "-b", "main")
	writeTestFile(t, filepath.Join(customRepo, "recipes/base/base.yaml"), "version: 1\nname: base\nprofiles:\n  apt:\n    packages: [curl]\n")
	runTestGit(t, customRepo, "add", ".")
	runTestGit(t, customRepo, "commit", "-m", "standalone recipes")

	if err := Get("file://"+customRepo, ""); err != nil {
		t.Fatalf("Get custom repo failed: %v", err)
	}
	chefRoot := filepath.Join(tmpHome, ".chef")
	if IsLegacyRepo(chefRoot) {
		t.Fatal("did not expect custom repo to be flagged as legacy")
	}
	wantDir := filepath.Join(chefRoot, "recipes")
	if got := ResolveRecipesDir(chefRoot); got != wantDir {
		t.Fatalf("ResolveRecipesDir(custom) = %q, want %q", got, wantDir)
	}
}

func TestResolveRealChefUserElevationEnvVars(t *testing.T) {
	usersByName := map[string]*user.User{
		"alice": {Username: "alice", Uid: "1001", Gid: "1001", HomeDir: "/home/alice"},
		"bob":   {Username: "bob", Uid: "1002", Gid: "1002", HomeDir: "/home/bob"},
		"carol": {Username: "carol", Uid: "1003", Gid: "1003", HomeDir: "/home/carol"},
	}
	usersByUID := map[string]*user.User{
		"1003": usersByName["carol"],
	}
	lookupUser := func(name string) (*user.User, error) {
		if u, ok := usersByName[name]; ok {
			return u, nil
		}
		return nil, fmt.Errorf("unknown user %s", name)
	}
	lookupUID := func(uid string) (*user.User, error) {
		if u, ok := usersByUID[uid]; ok {
			return u, nil
		}
		return nil, fmt.Errorf("unknown uid %s", uid)
	}
	fallbackHuman := func() *user.User {
		return &user.User{Username: "first", HomeDir: "/home/first"}
	}
	rootHome := func() (string, error) { return "/root", nil }

	// 1. CHEF_USER takes top priority when elevated
	u, h := resolveRealChefUserWith(0, func(k string) string {
		if k == "CHEF_USER" {
			return "alice"
		}
		return ""
	}, lookupUser, lookupUID, func() string { return "" }, fallbackHuman, rootHome)
	if u != "alice" || h != "/home/alice" {
		t.Fatalf("CHEF_USER resolution = (%q, %q), want (alice, /home/alice)", u, h)
	}

	// 2. DOAS_USER resolved when SUDO_USER and CHEF_USER are absent
	u, h = resolveRealChefUserWith(0, func(k string) string {
		if k == "DOAS_USER" {
			return "bob"
		}
		return ""
	}, lookupUser, lookupUID, func() string { return "" }, fallbackHuman, rootHome)
	if u != "bob" || h != "/home/bob" {
		t.Fatalf("DOAS_USER resolution = (%q, %q), want (bob, /home/bob)", u, h)
	}

	// 3. PKEXEC_UID resolved via numeric UID lookup
	u, h = resolveRealChefUserWith(0, func(k string) string {
		if k == "PKEXEC_UID" {
			return "1003"
		}
		return ""
	}, lookupUser, lookupUID, func() string { return "" }, fallbackHuman, rootHome)
	if u != "carol" || h != "/home/carol" {
		t.Fatalf("PKEXEC_UID resolution = (%q, %q), want (carol, /home/carol)", u, h)
	}
}
