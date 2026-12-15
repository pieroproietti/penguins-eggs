package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"penguins-eggs/src/chef/pkg/tui"
)

func TestCookCmdFlags(t *testing.T) {
	cmd := newRootCmd()

	pkgFlag := cmd.Flags().Lookup("pkg")
	if pkgFlag == nil {
		t.Fatal("expected --pkg flag to exist")
	}

	if familyFlag := cmd.Flags().Lookup("family"); familyFlag != nil {
		t.Fatal("expected removed --family flag to be absent")
	}

	pullFlag := cmd.Flags().Lookup("pull")
	if pullFlag == nil {
		t.Fatal("expected --pull flag to exist")
	}
	if pullFlag.Shorthand != "p" {
		t.Errorf("expected shorthand 'p' for --pull, got %q", pullFlag.Shorthand)
	}

	urlFlag := cmd.Flags().Lookup("url")
	if urlFlag == nil {
		t.Fatal("expected --url flag to exist")
	}
	if urlFlag.Shorthand != "u" {
		t.Errorf("expected shorthand 'u' for --url, got %q", urlFlag.Shorthand)
	}

	branchFlag := cmd.Flags().Lookup("branch")
	if branchFlag == nil {
		t.Fatal("expected --branch flag to exist")
	}
	if branchFlag.Shorthand != "b" {
		t.Errorf("expected shorthand 'b' for --branch, got %q", branchFlag.Shorthand)
	}

	verFlag := cmd.Flags().Lookup("version")
	if verFlag == nil {
		t.Fatal("expected --version flag to exist")
	}
	if verFlag.Shorthand != "v" {
		t.Errorf("expected shorthand 'v' for --version, got %q", verFlag.Shorthand)
	}
}

func TestChefVersionAndHelp(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"-v"}, {"version"}} {
		c := newRootCmd()
		var out bytes.Buffer
		c.SetOut(&out)
		c.SetArgs(args)
		if err := c.Execute(); err != nil {
			t.Fatalf("chef %v failed: %v", args, err)
		}
		if !strings.Contains(out.String(), "chef ") {
			t.Fatalf("expected version output for %v, got %q", args, out.String())
		}
	}

	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}} {
		c := newRootCmd()
		var out bytes.Buffer
		c.SetOut(&out)
		c.SetArgs(args)
		if err := c.Execute(); err != nil {
			t.Fatalf("chef %v failed: %v", args, err)
		}
		if strings.Contains(out.String(), "Available Commands:") {
			t.Fatalf("did not expect 'Available Commands:' in root chef help, got:\n%s", out.String())
		}
		if !strings.Contains(out.String(), "chef [recipe.yaml]") {
			t.Fatalf("expected 'chef [recipe.yaml]' usage in help, got:\n%s", out.String())
		}
	}
}

func TestCookDryRunDoesNotExecuteOrWrite(t *testing.T) {
	// No executables are available: preview must not even query the host.
	t.Setenv("PATH", t.TempDir())
	for _, pkgMgr := range []string{"apt", "pacman", "dnf", "zypper", "apk"} {
		t.Run(pkgMgr, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "never-created")
			sysroot := filepath.Join(dir, "sysroot")
			if err := os.Mkdir(sysroot, 0755); err != nil {
				t.Fatal(err)
			}
			svc := "lightdm.service"
			if pkgMgr == "apk" {
				svc = "lightdm"
			}
			recipe := filepath.Join(dir, "recipe.yaml")
			text := "version: 1\nname: test\nsysroot: missing-default\nprofiles:\n  " + pkgMgr + ":\n    packages: [lightdm]\n    files:\n      - path: " + target + "\n        content: test\n    services: [" + svc + "]\n"
			if err := os.WriteFile(recipe, []byte(text), 0644); err != nil {
				t.Fatal(err)
			}
			cmd := newRootCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs([]string{recipe, "--dry-run", "--pkg", pkgMgr, "--sysroot", sysroot})
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), "packages: "+pkgMgr) {
				t.Fatalf("expected packages: %s in output, got: %s", pkgMgr, out.String())
			}
			if !strings.Contains(out.String(), "[init]") || !strings.Contains(out.String(), "sysroot:copy") {
				t.Fatalf("incomplete plan: %s", out.String())
			}
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatal("dry-run wrote configuration")
			}
		})
	}
}

func TestCookAutoDetectsPackageManagerWithoutDistro(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	origDetect := detectPkgMgrFn
	defer func() { detectPkgMgrFn = origDetect }()

	for _, pkgMgr := range []string{"apt", "pacman", "dnf", "zypper", "apk"} {
		t.Run(pkgMgr, func(t *testing.T) {
			detectPkgMgrFn = func() (string, error) {
				return pkgMgr, nil
			}
			dir := t.TempDir()
			recipe := filepath.Join(dir, "recipe.yaml")
			text := "version: 1\nname: autodetect\nprofiles:\n  " + pkgMgr + ":\n    packages: [curl]\n"
			if err := os.WriteFile(recipe, []byte(text), 0644); err != nil {
				t.Fatal(err)
			}

			cmd := newRootCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			// Notice: --pkg is not passed; package manager is detected directly
			cmd.SetArgs([]string{recipe, "--dry-run"})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("auto-detected cook failed for %s: %v", pkgMgr, err)
			}
			if !strings.Contains(out.String(), "packages: "+pkgMgr) {
				t.Fatalf("expected auto-detected package manager %s, got: %s", pkgMgr, out.String())
			}
		})
	}
}

func TestCookRejectsTargetOverrideDuringExecution(t *testing.T) {
	for _, args := range [][]string{
		{"nonexistent.yaml", "--pkg", "pacman"},
		{"nonexistent.yaml", "--init", "openrc"},
	} {
		cmd := newRootCmd()
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "only allowed with --dry-run") {
			t.Fatalf("override %v accepted: %v", args, err)
		}
	}
}

func TestCookDryRunAPTAlternativeInit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, initName := range []string{"sysv", "sysvinit", "openrc", "unknown"} {
		t.Run(initName, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "never-created")
			recipe := filepath.Join(dir, "recipe.yaml")
			text := "version: 1\nname: test\nprofiles:\n  apt:\n    packages: [lightdm]\n    files:\n      - path: " + target + "\n        content: test\n    services: [lightdm.service]\n"
			if err := os.WriteFile(recipe, []byte(text), 0644); err != nil {
				t.Fatal(err)
			}
			cmd := newRootCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs([]string{recipe, "--dry-run", "--pkg", "apt", "--init", initName})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("cook failed for apt with init %s: %v", initName, err)
			}
			if strings.Contains(out.String(), "[init]") {
				t.Fatalf("unexpected [init] phase in plan for apt with init %s: %s", initName, out.String())
			}
			if !strings.Contains(out.String(), "[packages]") || !strings.Contains(out.String(), "packages:install") {
				t.Fatalf("missing packages:install in plan for apt with init %s: %s", initName, out.String())
			}
		})
	}
}

func TestCookDryRunCrossPkgWithoutInit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, pkgMgr := range []string{"pacman", "dnf", "zypper"} {
		t.Run(pkgMgr, func(t *testing.T) {
			dir := t.TempDir()
			recipe := filepath.Join(dir, "recipe.yaml")
			text := "version: 1\nname: test\nprofiles:\n  " + pkgMgr + ":\n    packages: [lightdm]\n    services: [lightdm.service]\n"
			if err := os.WriteFile(recipe, []byte(text), 0644); err != nil {
				t.Fatal(err)
			}
			cmd := newRootCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs([]string{recipe, "--dry-run", "--pkg", pkgMgr})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("cross-pkg dry-run failed for %s without --init: %v", pkgMgr, err)
			}
			if !strings.Contains(out.String(), "[init]") || !strings.Contains(out.String(), "service:lightdm.service") {
				t.Fatalf("expected init phase with service in plan for %s: %s", pkgMgr, out.String())
			}
		})
	}
}

func TestCookDryRunAPKDefaultsToOpenRC(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	recipe := filepath.Join(dir, "recipe.yaml")
	text := "version: 1\nname: test\nprofiles:\n  apk:\n    packages: [chrony]\n    services: [chronyd]\n"
	if err := os.WriteFile(recipe, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
	cmd := newRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{recipe, "--dry-run", "--pkg", "apk"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("dry-run failed for apk: %v", err)
	}
	if !strings.Contains(out.String(), "packages: apk, init: openrc") {
		t.Fatalf("expected apk with openrc for apk dry-run, got: %s", out.String())
	}
	if !strings.Contains(out.String(), "service:chronyd") {
		t.Fatalf("expected OpenRC service step for apk dry-run, got: %s", out.String())
	}
}

func TestCookWithoutArgsNonInteractive(t *testing.T) {
	origIsTerm := isTerminalFn
	defer func() { isTerminalFn = origIsTerm }()
	isTerminalFn = func(f *os.File) bool { return false }

	cmd := newRootCmd()
	cmd.SetArgs([]string{})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "recipe argument required in non-interactive mode") {
		t.Fatalf("expected non-interactive error, got: %v", err)
	}
}

func TestCookWithoutArgsInteractiveCancelled(t *testing.T) {
	origIsTerm := isTerminalFn
	origPicker := runRecipePickerFn
	origFind := findRecipesFn
	defer func() {
		isTerminalFn = origIsTerm
		runRecipePickerFn = origPicker
		findRecipesFn = origFind
	}()

	isTerminalFn = func(f *os.File) bool { return true }
	findRecipesFn = func(dirs ...string) ([]tui.RecipeItem, error) {
		return []tui.RecipeItem{{Name: "dummy"}}, nil
	}
	runRecipePickerFn = func(dirs ...string) ([]string, error) {
		return nil, nil // simulated cancellation
	}

	cmd := newRootCmd()
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected nil error on cancelled picker, got: %v", err)
	}
}

func TestCookWithoutArgsInteractiveSelected(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	origIsTerm := isTerminalFn
	origPicker := runRecipePickerFn
	origFind := findRecipesFn
	defer func() {
		isTerminalFn = origIsTerm
		runRecipePickerFn = origPicker
		findRecipesFn = origFind
	}()

	dir := t.TempDir()
	recipe := filepath.Join(dir, "recipe.yaml")
	text := "version: 1\nname: interactive-test\ndescription: \"Interactive test recipe\"\nprofiles:\n  apt:\n    packages: [curl]\n"
	if err := os.WriteFile(recipe, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}

	isTerminalFn = func(f *os.File) bool { return true }
	findRecipesFn = func(dirs ...string) ([]tui.RecipeItem, error) {
		return []tui.RecipeItem{{Name: "interactive-test", Path: recipe}}, nil
	}
	runRecipePickerFn = func(dirs ...string) ([]string, error) {
		return []string{recipe}, nil
	}

	cmd := newRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--dry-run", "--pkg", "apt"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("cook with picker failed: %v", err)
	}
	if !strings.Contains(out.String(), "interactive-test") || !strings.Contains(out.String(), "packages:install") {
		t.Fatalf("unexpected plan output: %s", out.String())
	}
}

func TestCookAutoDownloadsWhenRecipesMissing(t *testing.T) {
	origIsTerm := isTerminalFn
	origPicker := runRecipePickerFn
	origFind := findRecipesFn
	origGet := chefGetFn
	defer func() {
		isTerminalFn = origIsTerm
		runRecipePickerFn = origPicker
		findRecipesFn = origFind
		chefGetFn = origGet
	}()

	getCalled := false
	isTerminalFn = func(f *os.File) bool { return true }
	findRecipesFn = func(dirs ...string) ([]tui.RecipeItem, error) {
		return nil, nil // No recipes found initially
	}
	chefGetFn = func(repoURL, branch string) error {
		getCalled = true
		return nil
	}
	runRecipePickerFn = func(dirs ...string) ([]string, error) {
		return nil, nil
	}

	cmd := newRootCmd()
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}
	if !getCalled {
		t.Fatal("expected chef.Get to be called automatically when no recipes are found")
	}
}

func TestCookPullFlagTriggersDownload(t *testing.T) {
	origIsTerm := isTerminalFn
	origGet := chefGetFn
	defer func() {
		isTerminalFn = origIsTerm
		chefGetFn = origGet
	}()

	isTerminalFn = func(f *os.File) bool { return false }
	var gotURL, gotBranch string
	getCalled := false
	chefGetFn = func(repoURL, branch string) error {
		getCalled = true
		gotURL = repoURL
		gotBranch = branch
		return nil
	}

	cmd := newRootCmd()
	cmd.SetArgs([]string{"--pull", "--url", "https://example.com/chef.git", "--branch", "devel"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected nil error on non-interactive --pull, got: %v", err)
	}
	if !getCalled {
		t.Fatal("expected chef.Get to be called when --pull is passed")
	}
	if gotURL != "https://example.com/chef.git" || gotBranch != "devel" {
		t.Fatalf("unexpected url/branch passed to chef.Get: %q / %q", gotURL, gotBranch)
	}
}

func TestCookMigratesLegacyChefRepoAndResolvesSparsePath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("CHEF_RECIPES_DIR", "")

	// Run from an empty working directory (like artisan@naked:~$).
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	emptyWD := t.TempDir()
	if err := os.Chdir(emptyWD); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	// Pre-populate ~/.chef with a stale legacy penguins-chef clone containing "debian:" profile.
	chefRoot := filepath.Join(tmpHome, ".chef")
	if err := os.MkdirAll(filepath.Join(chefRoot, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chefRoot, ".git/config"), []byte("[remote \"origin\"]\n\turl = https://github.com/pieroproietti/penguins-chef\n"), 0644); err != nil {
		t.Fatal(err)
	}
	oldColibri := filepath.Join(chefRoot, "recipes/costumes/colibri/colibri.yaml")
	if err := os.MkdirAll(filepath.Dir(oldColibri), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldColibri, []byte("version: 1\nname: colibri\nprofiles:\n  debian:\n    packages: [xfce4-whiskermenu-plugin]\n"), 0644); err != nil {
		t.Fatal(err)
	}

	origGet := chefGetFn
	defer func() { chefGetFn = origGet }()

	migrated := false
	chefGetFn = func(repoURL, branch string) error {
		migrated = true
		// Simulate chef.Get replacing legacy ~/.chef with sparse-checkout of penguins-eggs.
		if err := os.RemoveAll(chefRoot); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(chefRoot, ".git"), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(chefRoot, ".git/config"), []byte("[remote \"origin\"]\n\turl = https://github.com/pieroproietti/penguins-eggs\n"), 0644); err != nil {
			return err
		}
		newColibri := filepath.Join(chefRoot, "src/chef/recipes/costumes/colibri/colibri.yaml")
		if err := os.MkdirAll(filepath.Dir(newColibri), 0755); err != nil {
			return err
		}
		return os.WriteFile(newColibri, []byte("version: 1\nname: colibri\nprofiles:\n  apt:\n    packages: [xfce4-whiskermenu-plugin]\n"), 0644)
	}

	cmd := newRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"costumes/colibri", "--dry-run", "--pkg", "apt"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected legacy ~/.chef to migrate and cook costumes/colibri cleanly, got: %v", err)
	}
	if !migrated {
		t.Fatal("expected automatic migration when ~/.chef still points to legacy penguins-chef")
	}
	if !strings.Contains(out.String(), "colibri (packages: apt") {
		t.Fatalf("unexpected dry-run output: %s", out.String())
	}
}

func TestCookMultiRecipesCLIAndLeafNames(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	tmpRecipes := t.TempDir()
	t.Setenv("CHEF_RECIPES_DIR", tmpRecipes)

	origFind := findRecipesFn
	findRecipesFn = func(dirs ...string) ([]tui.RecipeItem, error) {
		return tui.FindRecipes(tmpRecipes)
	}
	defer func() { findRecipesFn = origFind }()

	colibriDir := filepath.Join(tmpRecipes, "costumes", "colibri")
	colibriSysroot := filepath.Join(colibriDir, "sysroot")
	develDir := filepath.Join(tmpRecipes, "development")
	sysDir := filepath.Join(tmpRecipes, "system")
	for _, d := range []string{colibriSysroot, develDir, sysDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(colibriDir, "colibri.yaml"), []byte("version: 1\nname: colibri\nhostname: colibri\nsysroot: sysroot\nprofiles:\n  apt:\n    packages: [xfce4]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(develDir, "devel.yaml"), []byte("version: 1\nname: devel\nprofiles:\n  apt:\n    packages: [golang]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sysDir, "calamares.yaml"), []byte("version: 1\nname: calamares\nprofiles:\n  apt:\n    packages: [calamares]\n"), 0644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "bare-leaf-names", args: []string{"colibri", "devel", "calamares", "--dry-run", "--pkg", "apt"}},
		{name: "category-paths", args: []string{"costumes/colibri", "development/devel", "system/calamares", "--dry-run", "--pkg", "apt"}},
		{name: "comma-separated", args: []string{"colibri,devel,calamares", "--dry-run", "--pkg", "apt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newRootCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs(tc.args)
			if err := cmd.Execute(); err != nil {
				t.Fatalf("chef %v failed: %v", tc.args, err)
			}
			got := out.String()
			if !strings.Contains(got, "colibri + devel + calamares (packages: apt") {
				t.Fatalf("missing combined plan header in:\n%s", got)
			}
			for _, expected := range []string{"xfce4", "golang", "calamares", "hostname:colibri", "sysroot:copy"} {
				if !strings.Contains(got, expected) {
					t.Fatalf("expected %q in combined plan output:\n%s", expected, got)
				}
			}
		})
	}
}

func TestCookInteractiveMultiSelected(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	origIsTerm := isTerminalFn
	origPicker := runRecipePickerFn
	origFind := findRecipesFn
	defer func() {
		isTerminalFn = origIsTerm
		runRecipePickerFn = origPicker
		findRecipesFn = origFind
	}()

	dir := t.TempDir()
	r1 := filepath.Join(dir, "r1.yaml")
	r2 := filepath.Join(dir, "r2.yaml")
	if err := os.WriteFile(r1, []byte("version: 1\nname: alpha\nprofiles:\n  apt:\n    packages: [curl]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r2, []byte("version: 1\nname: beta\nprofiles:\n  apt:\n    packages: [jq]\n"), 0644); err != nil {
		t.Fatal(err)
	}

	isTerminalFn = func(f *os.File) bool { return true }
	findRecipesFn = func(dirs ...string) ([]tui.RecipeItem, error) {
		return []tui.RecipeItem{{Name: "alpha", Path: r1}, {Name: "beta", Path: r2}}, nil
	}
	runRecipePickerFn = func(dirs ...string) ([]string, error) {
		return []string{r1, r2}, nil
	}

	cmd := newRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--dry-run", "--pkg", "apt"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("interactive multi-select cook failed: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "alpha + beta") || !strings.Contains(got, "curl") || !strings.Contains(got, "jq") {
		t.Fatalf("unexpected combined output:\n%s", got)
	}
}
