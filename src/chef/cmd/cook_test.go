package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"penguins-eggs/src/chef/pkg/tui"
)

func TestCookCmdFlags(t *testing.T) {
	cmd := newRootCmd()

	scriptFlag := cmd.Flags().Lookup("script")
	if scriptFlag == nil {
		t.Fatal("expected --script flag to exist")
	}
	if scriptFlag.Shorthand != "s" {
		t.Errorf("expected shorthand 's' for --script, got %q", scriptFlag.Shorthand)
	}

	if dryRunFlag := cmd.Flags().Lookup("dry-run"); dryRunFlag != nil {
		t.Fatal("expected removed --dry-run flag to be absent")
	}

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
		if !strings.Contains(out.String(), "chef [recipe.yaml]") || !strings.Contains(out.String(), "--script") {
			t.Fatalf("expected 'chef [recipe.yaml]' and '--script' usage in help, got:\n%s", out.String())
		}
	}
}

func TestCookScriptDoesNotExecuteOrWrite(t *testing.T) {
	// No executables are available: --script must not query or mutate the host.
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
			cmd.SetArgs([]string{recipe, "--script", "--pkg", pkgMgr, "--sysroot", sysroot})
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			got := out.String()
			if !strings.HasPrefix(got, "#!/bin/sh\n") {
				t.Fatalf("expected POSIX shell shebang, got:\n%s", got)
			}
			if !strings.Contains(got, "packages: "+pkgMgr) {
				t.Fatalf("expected packages: %s in script header, got:\n%s", pkgMgr, got)
			}
			if !strings.Contains(got, "# --- Init ---") || !strings.Contains(got, "rsync -aAXc") {
				t.Fatalf("incomplete script:\n%s", got)
			}
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatal("--script wrote configuration to host")
			}
		})
	}
}

func TestCookScriptAutoDetectsPackageManagerWithoutDistro(t *testing.T) {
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
			// --pkg is not passed; package manager is detected directly from host.
			cmd.SetArgs([]string{recipe, "--script"})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("auto-detected --script failed for %s: %v", pkgMgr, err)
			}
			if !strings.Contains(out.String(), "packages: "+pkgMgr) {
				t.Fatalf("expected auto-detected package manager %s, got:\n%s", pkgMgr, out.String())
			}
		})
	}
}

func TestCookRejectsTargetOverrideWithoutScript(t *testing.T) {
	for _, args := range [][]string{
		{"nonexistent.yaml", "--pkg", "pacman"},
		{"nonexistent.yaml", "--init", "openrc"},
	} {
		cmd := newRootCmd()
		cmd.SetArgs(args)
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "only allowed with --script") {
			t.Fatalf("override %v accepted: %v", args, err)
		}
	}
}

func TestCookScriptAPTAlternativeInit(t *testing.T) {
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
			cmd.SetArgs([]string{recipe, "--script", "--pkg", "apt", "--init", initName})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("script failed for apt with init %s: %v", initName, err)
			}
			if strings.Contains(out.String(), "# --- Init ---") || strings.Contains(out.String(), "systemctl") {
				t.Fatalf("unexpected init commands in script for apt with init %s:\n%s", initName, out.String())
			}
			if !strings.Contains(out.String(), "apt-get install -y -- lightdm") {
				t.Fatalf("missing apt-get install in script for apt with init %s:\n%s", initName, out.String())
			}
		})
	}
}

func TestCookScriptCrossPkgWithoutInit(t *testing.T) {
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
			cmd.SetArgs([]string{recipe, "--script", "--pkg", pkgMgr})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("cross-pkg --script failed for %s without --init: %v", pkgMgr, err)
			}
			if !strings.Contains(out.String(), "systemctl enable") || !strings.Contains(out.String(), "lightdm.service") {
				t.Fatalf("expected systemd enable command in script for %s:\n%s", pkgMgr, out.String())
			}
		})
	}
}

func TestCookScriptAPKDefaultsToOpenRC(t *testing.T) {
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
	cmd.SetArgs([]string{recipe, "--script", "--pkg", "apk"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("--script failed for apk: %v", err)
	}
	if !strings.Contains(out.String(), "packages: apk, init: openrc") {
		t.Fatalf("expected apk with openrc for apk --script, got:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "rc-update add chronyd default") {
		t.Fatalf("expected OpenRC service command for apk --script, got:\n%s", out.String())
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

func TestCookWithoutArgsInteractiveCancelledDoesNotElevate(t *testing.T) {
	origIsTerm := isTerminalFn
	origPicker := runRecipePickerFn
	origFind := findRecipesFn
	origEuid := geteuidFn
	origElevate := elevateChefFn
	defer func() {
		isTerminalFn = origIsTerm
		runRecipePickerFn = origPicker
		findRecipesFn = origFind
		geteuidFn = origEuid
		elevateChefFn = origElevate
	}()

	elevateCalled := false
	geteuidFn = func() int { return 1000 }
	elevateChefFn = func(cmd *cobra.Command, recipePaths []string, sysroot string) error {
		elevateCalled = true
		return nil
	}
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
	if elevateCalled {
		t.Fatal("cancelled picker must not trigger privilege elevation")
	}
}

func TestCookWithoutArgsInteractiveSelectedScript(t *testing.T) {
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
	cmd.SetArgs([]string{"-s", "--pkg", "apt"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("cook with picker and -s failed: %v", err)
	}
	if !strings.Contains(out.String(), "interactive-test") || !strings.Contains(out.String(), "apt-get install -y -- curl") {
		t.Fatalf("unexpected script output:\n%s", out.String())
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
	cmd.SetArgs([]string{"costumes/colibri", "--script", "--pkg", "apt"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected legacy ~/.chef to migrate and generate script for costumes/colibri cleanly, got: %v", err)
	}
	if !migrated {
		t.Fatal("expected automatic migration when ~/.chef still points to legacy penguins-chef")
	}
	if !strings.Contains(out.String(), "# Recipe: colibri (packages: apt") {
		t.Fatalf("unexpected script output:\n%s", out.String())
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
		{name: "bare-leaf-names", args: []string{"colibri", "devel", "calamares", "--script", "--pkg", "apt"}},
		{name: "category-paths", args: []string{"costumes/colibri", "development/devel", "system/calamares", "--script", "--pkg", "apt"}},
		{name: "comma-separated", args: []string{"colibri,devel,calamares", "--script", "--pkg", "apt"}},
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
			if !strings.Contains(got, "# Recipe: colibri + devel + calamares (packages: apt") {
				t.Fatalf("missing combined script header in:\n%s", got)
			}
			for _, expected := range []string{"apt-get install -y -- xfce4 golang calamares", "colibri", "rsync -aAXc"} {
				if !strings.Contains(got, expected) {
					t.Fatalf("expected %q in combined script output:\n%s", expected, got)
				}
			}
		})
	}
}

func TestCookInteractiveMultiSelectedAutoElevatesWhenNotRoot(t *testing.T) {
	origIsTerm := isTerminalFn
	origPicker := runRecipePickerFn
	origFind := findRecipesFn
	origDetect := detectPkgMgrFn
	origEuid := geteuidFn
	origElevate := elevateChefFn
	defer func() {
		isTerminalFn = origIsTerm
		runRecipePickerFn = origPicker
		findRecipesFn = origFind
		detectPkgMgrFn = origDetect
		geteuidFn = origEuid
		elevateChefFn = origElevate
	}()

	dir := t.TempDir()
	r1 := filepath.Join(dir, "colibri.yaml")
	r2 := filepath.Join(dir, "devel.yaml")
	r3 := filepath.Join(dir, "calamares.yaml")
	if err := os.WriteFile(r1, []byte("version: 1\nname: colibri\nprofiles:\n  apt:\n    packages: [xfce4]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r2, []byte("version: 1\nname: devel\nprofiles:\n  apt:\n    packages: [golang]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r3, []byte("version: 1\nname: calamares\nprofiles:\n  apt:\n    packages: [calamares]\n"), 0644); err != nil {
		t.Fatal(err)
	}

	isTerminalFn = func(f *os.File) bool { return true }
	detectPkgMgrFn = func() (string, error) { return "apt", nil }
	geteuidFn = func() int { return 1000 }
	findRecipesFn = func(dirs ...string) ([]tui.RecipeItem, error) {
		return []tui.RecipeItem{
			{Name: "colibri", Path: r1},
			{Name: "devel", Path: r2},
			{Name: "calamares", Path: r3},
		}, nil
	}
	runRecipePickerFn = func(dirs ...string) ([]string, error) {
		return []string{r1, r2, r3}, nil
	}

	var elevatedPaths []string
	var elevatedSysroot string
	elevateChefFn = func(cmd *cobra.Command, recipePaths []string, sysroot string) error {
		elevatedPaths = append([]string(nil), recipePaths...)
		elevatedSysroot = sysroot
		return nil
	}

	cmd := newRootCmd()
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("interactive multi-select auto-elevate failed: %v", err)
	}
	want := []string{r1, r2, r3}
	if !reflect.DeepEqual(elevatedPaths, want) || elevatedSysroot != "" {
		t.Fatalf("elevatedPaths = %v (sysroot=%q), want %v", elevatedPaths, elevatedSysroot, want)
	}
}

func TestCookCLIMultiAutoElevatesAndValidatesBeforePrompting(t *testing.T) {
	origDetect := detectPkgMgrFn
	origEuid := geteuidFn
	origElevate := elevateChefFn
	origFind := findRecipesFn
	defer func() {
		detectPkgMgrFn = origDetect
		geteuidFn = origEuid
		elevateChefFn = origElevate
		findRecipesFn = origFind
	}()

	tmpRecipes := t.TempDir()
	t.Setenv("CHEF_RECIPES_DIR", tmpRecipes)
	r1 := filepath.Join(tmpRecipes, "costumes", "colibri", "colibri.yaml")
	r2 := filepath.Join(tmpRecipes, "development", "devel.yaml")
	if err := os.MkdirAll(filepath.Dir(r1), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(r2), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r1, []byte("version: 1\nname: colibri\nprofiles:\n  apt:\n    packages: [xfce4]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r2, []byte("version: 1\nname: devel\nprofiles:\n  apt:\n    packages: [golang]\n"), 0644); err != nil {
		t.Fatal(err)
	}

	detectPkgMgrFn = func() (string, error) { return "apt", nil }
	geteuidFn = func() int { return 1000 }
	findRecipesFn = func(dirs ...string) ([]tui.RecipeItem, error) {
		return tui.FindRecipes(tmpRecipes)
	}

	elevateCalled := false
	var gotPaths []string
	elevateChefFn = func(cmd *cobra.Command, recipePaths []string, sysroot string) error {
		elevateCalled = true
		gotPaths = append([]string(nil), recipePaths...)
		return nil
	}

	// 1. Invalid recipe must fail before calling elevateChefFn.
	badCmd := newRootCmd()
	badCmd.SetArgs([]string{"nonexistent-recipe"})
	if err := badCmd.Execute(); err == nil {
		t.Fatal("expected error for nonexistent recipe")
	}
	if elevateCalled {
		t.Fatal("must not request sudo elevation when recipe validation fails")
	}

	// 2. Valid leaf recipes elevate with resolved file paths.
	okCmd := newRootCmd()
	okCmd.SetArgs([]string{"colibri", "devel"})
	if err := okCmd.Execute(); err != nil {
		t.Fatalf("CLI auto-elevate failed: %v", err)
	}
	if !elevateCalled || !reflect.DeepEqual(gotPaths, []string{r1, r2}) {
		t.Fatalf("got elevated paths %v, want [%s %s]", gotPaths, r1, r2)
	}
}

func TestDefaultElevateChefUsesSudoAndGuardsRecursion(t *testing.T) {
	origIsTerm := isTerminalFn
	origEuid := geteuidFn
	defer func() {
		isTerminalFn = origIsTerm
		geteuidFn = origEuid
	}()

	isTerminalFn = func(f *os.File) bool { return true }
	geteuidFn = func() int { return 1000 }

	// 1. Recursion guard when CHEF_ELEVATED=1
	t.Setenv("CHEF_ELEVATED", "1")
	c := newRootCmd()
	if err := defaultElevateChef(c, []string{"/tmp/r.yaml"}, ""); err == nil || !strings.Contains(err.Error(), "did not grant root") {
		t.Fatalf("expected recursion guard error, got: %v", err)
	}
	t.Setenv("CHEF_ELEVATED", "")

	// 2. Fake sudo binary records arguments
	fakeBinDir := t.TempDir()
	argsRecord := filepath.Join(fakeBinDir, "sudo-args.txt")
	fakeSudo := filepath.Join(fakeBinDir, "sudo")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + argsRecord + "'\n"
	if err := os.WriteFile(fakeSudo, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBinDir)

	r1 := filepath.Join(fakeBinDir, "one.yaml")
	r2 := filepath.Join(fakeBinDir, "two.yaml")
	sysDir := filepath.Join(fakeBinDir, "sysroot")
	if err := defaultElevateChef(c, []string{r1, r2}, sysDir); err != nil {
		t.Fatalf("defaultElevateChef with fake sudo failed: %v", err)
	}
	recorded, err := os.ReadFile(argsRecord)
	if err != nil {
		t.Fatalf("expected fake sudo to run: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(recorded)), "\n")
	if len(lines) != 6 {
		t.Fatalf("unexpected sudo args (%d): %v", len(lines), lines)
	}
	if lines[1] != "--sysroot" || lines[2] != sysDir || lines[3] != "--" || lines[4] != r1 || lines[5] != r2 {
		t.Fatalf("unexpected forwarded args to elevated chef: %v", lines)
	}
}
