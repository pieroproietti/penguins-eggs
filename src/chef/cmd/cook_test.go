package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"penguins-eggs/src/chef/pkg/tui"
	"penguins-eggs/src/sys"
)

func TestCookCmdFlags(t *testing.T) {
	cmd := cookCmd()

	pkgFlag := cmd.Flags().Lookup("pkg")
	if pkgFlag == nil {
		t.Fatal("expected --pkg flag to exist")
	}

	familyFlag := cmd.Flags().Lookup("family")
	if familyFlag == nil {
		t.Fatal("expected legacy --family alias flag to exist")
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
			cmd := cookCmd()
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

			cmd := cookCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			// Notice: neither --pkg nor --family is passed; package manager is detected directly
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
	for _, flagName := range []string{"--pkg", "--family"} {
		cmd := cookCmd()
		cmd.SetArgs([]string{"nonexistent.yaml", flagName, "pacman"})
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "only allowed with --dry-run") {
			t.Fatalf("override %s accepted: %v", flagName, err)
		}
	}
}

func TestCookRejectsConflictingPkgAndFamilyFlags(t *testing.T) {
	cmd := cookCmd()
	cmd.SetArgs([]string{"nonexistent.yaml", "--dry-run", "--pkg", "apt", "--family", "fedora"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "conflicting --pkg") {
		t.Fatalf("expected conflicting --pkg/--family error, got: %v", err)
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
			cmd := cookCmd()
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
			cmd := cookCmd()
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
	cmd := cookCmd()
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

func TestCookLegacyFamilyAliasesRemainCompatible(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	cases := []struct {
		family   string
		wantPlan string
		wantInit bool
	}{
		{"debian", "packages: apt, init: systemd", true},
		{"devuan", "packages: apt, init: sysvinit", false},
		{"openkylin", "packages: apt, init: systemd", true},
		{"archlinux", "packages: pacman, init: systemd", true},
		{"fedora", "packages: dnf, init: systemd", true},
		{"opensuse", "packages: zypper, init: systemd", true},
		{"alpine", "packages: apk, init: openrc", false},
	}

	for _, tc := range cases {
		t.Run(tc.family, func(t *testing.T) {
			dir := t.TempDir()
			recipe := filepath.Join(dir, "recipe.yaml")
			// Also uses legacy profile names in YAML to verify end-to-end ~/.chef backward compatibility
			text := `version: 1
name: legacy
profiles:
  debian:
    packages: [lightdm]
    services: [lightdm.service]
  archlinux:
    packages: [lightdm]
    services: [lightdm.service]
  fedora:
    packages: [lightdm]
    services: [lightdm.service]
  opensuse:
    packages: [lightdm]
    services: [lightdm.service]
  alpine:
    packages: [lightdm]
`
			if err := os.WriteFile(recipe, []byte(text), 0644); err != nil {
				t.Fatal(err)
			}
			cmd := cookCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs([]string{recipe, "--dry-run", "--family", tc.family})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("dry-run failed for legacy family %s: %v", tc.family, err)
			}
			if !strings.Contains(out.String(), tc.wantPlan) {
				t.Fatalf("expected %q for --family %s, got: %s", tc.wantPlan, tc.family, out.String())
			}
			if tc.wantInit != strings.Contains(out.String(), "[init]") {
				t.Fatalf("unexpected [init] presence for --family %s: %s", tc.family, out.String())
			}
		})
	}
}

func TestCookWithoutArgsNonInteractive(t *testing.T) {
	origIsTerm := isTerminalFn
	defer func() { isTerminalFn = origIsTerm }()
	isTerminalFn = func(f *os.File) bool { return false }

	cmd := cookCmd()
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
	runRecipePickerFn = func(dirs ...string) (string, error) {
		return "", nil // simulated cancellation
	}

	cmd := cookCmd()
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
	runRecipePickerFn = func(dirs ...string) (string, error) {
		return recipe, nil
	}

	cmd := cookCmd()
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
	runRecipePickerFn = func(dirs ...string) (string, error) {
		return "", nil
	}

	cmd := cookCmd()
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

	cmd := cookCmd()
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

func TestHostIdentityForExportLog(t *testing.T) {
	tests := []struct {
		name string
		info map[string]string
		want string
	}{
		{"codename", map[string]string{"ID": "Debian", "VERSION_CODENAME": "Bookworm", "VERSION_ID": "12"}, "debian-bookworm"},
		{"release fallback", map[string]string{"ID": "Arch Linux", "VERSION_ID": "rolling release"}, "arch-linux-rolling-release"},
		{"distribution only", map[string]string{"ID": "Alpine"}, "alpine"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hostIdentity(sys.OSReleaseFromMap(tt.info))
			if got != tt.want {
				t.Fatalf("hostIdentity() = %q, want %q", got, tt.want)
			}
		})
	}
}
