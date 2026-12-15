package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"penguins-eggs/src/chef/pkg/tui"
)

func TestChefCompletionGenerateAndInstall(t *testing.T) {
	for _, shell := range []string{"", "bash", "zsh", "fish", "powershell"} {
		name := shell
		if name == "" {
			name = "default-bash"
		}
		t.Run("generate-"+name, func(t *testing.T) {
			var out bytes.Buffer
			rootCmd.SetOut(&out)
			rootCmd.SetErr(&out)
			args := []string{"completion"}
			if shell != "" {
				args = append(args, shell)
			}
			rootCmd.SetArgs(args)
			t.Cleanup(func() {
				rootCmd.SetOut(nil)
				rootCmd.SetErr(nil)
				rootCmd.SetArgs(nil)
			})

			if err := rootCmd.Execute(); err != nil {
				t.Fatalf("completion %s failed: %v", name, err)
			}
			if !strings.Contains(out.String(), "chef") {
				t.Fatalf("expected completion script for %s to mention chef, got %q", name, out.String())
			}
		})
	}

	t.Run("install-custom-root-all", func(t *testing.T) {
		tmpRoot := t.TempDir()
		var out bytes.Buffer
		rootCmd.SetOut(&out)
		rootCmd.SetErr(&out)
		rootCmd.SetArgs([]string{"completion", "--install", "--root", tmpRoot})
		t.Cleanup(func() {
			rootCmd.SetOut(nil)
			rootCmd.SetErr(nil)
			rootCmd.SetArgs(nil)
		})

		if err := rootCmd.Execute(); err != nil {
			t.Fatalf("completion --install failed: %v", err)
		}

		expected := []string{
			filepath.Join(tmpRoot, "usr/share/bash-completion/completions/chef"),
			filepath.Join(tmpRoot, "usr/share/zsh/vendor-completions/_chef"),
			filepath.Join(tmpRoot, "usr/share/fish/vendor_completions.d/chef.fish"),
		}
		for _, p := range expected {
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("expected completion file %s: %v", p, err)
			}
			if len(data) == 0 {
				t.Fatalf("completion file %s is empty", p)
			}
		}
	})

	t.Run("install-custom-root-single-shell", func(t *testing.T) {
		tmpRoot := t.TempDir()
		var out bytes.Buffer
		rootCmd.SetOut(&out)
		rootCmd.SetErr(&out)
		rootCmd.SetArgs([]string{"completion", "bash", "--install", "--root", tmpRoot})
		t.Cleanup(func() {
			rootCmd.SetOut(nil)
			rootCmd.SetErr(nil)
			rootCmd.SetArgs(nil)
		})

		if err := rootCmd.Execute(); err != nil {
			t.Fatalf("completion bash --install failed: %v", err)
		}

		bashPath := filepath.Join(tmpRoot, "usr/share/bash-completion/completions/chef")
		if _, err := os.Stat(bashPath); err != nil {
			t.Fatalf("expected bash completion at %s: %v", bashPath, err)
		}
		zshPath := filepath.Join(tmpRoot, "usr/share/zsh/vendor-completions/_chef")
		if _, err := os.Stat(zshPath); !os.IsNotExist(err) {
			t.Fatalf("did not expect zsh completion when installing bash only")
		}
	})
}

func TestChefDynamicCompletions(t *testing.T) {
	t.Run("help-hides-completion-command", func(t *testing.T) {
		var out bytes.Buffer
		rootCmd.SetOut(&out)
		rootCmd.SetErr(&out)
		rootCmd.SetArgs([]string{"help"})
		t.Cleanup(func() {
			rootCmd.SetOut(nil)
			rootCmd.SetErr(nil)
			rootCmd.SetArgs(nil)
		})

		if err := rootCmd.Execute(); err != nil {
			t.Fatalf("help failed: %v", err)
		}
		if strings.Contains(out.String(), "completion") {
			t.Fatalf("did not expect hidden 'completion' command in chef help, got:\n%s", out.String())
		}
	})

	t.Run("top-level-recipes-and-flags-without-subcommands", func(t *testing.T) {
		tmpRecipes := t.TempDir()
		deDir := filepath.Join(tmpRecipes, "de")
		costumeDir := filepath.Join(tmpRecipes, "costumes", "colibri")
		if err := os.MkdirAll(deDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(costumeDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(deDir, "xfce4.yaml"), []byte("version: 1\nname: xfce4-desktop\ndescription: XFCE desktop\nprofiles:\n  apt:\n    packages: [xfce4]\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(costumeDir, "colibri.yaml"), []byte("version: 1\nname: colibri\ndescription: Colibri costume\nprofiles:\n  apt:\n    packages: [xfce4]\n"), 0644); err != nil {
			t.Fatal(err)
		}

		t.Setenv("CHEF_RECIPES_DIR", tmpRecipes)
		origFind := findRecipesFn
		findRecipesFn = func(dirs ...string) ([]tui.RecipeItem, error) {
			return tui.FindRecipes(tmpRecipes)
		}
		defer func() { findRecipesFn = origFind }()

		cmd := newRootCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"__complete", ""})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("__complete failed: %v", err)
		}
		got := out.String()
		for _, key := range []string{"de/xfce4", "costumes/colibri"} {
			if !strings.Contains(got, key+"\t") {
				t.Fatalf("expected recipe suggestion %q in top-level completion:\n%s", key, got)
			}
			if _, ok := resolveRecipePath(key); !ok {
				t.Fatalf("expected suggested key %q to resolve via resolveRecipePath", key)
			}
		}
		for _, forbidden := range []string{"cook\t", "completion\t", "version\t", "help\t", "tools\t", "export\t", "_gen_docs\t"} {
			if strings.Contains(got, forbidden) {
				t.Fatalf("did not expect %q subcommand in completion, got:\n%s", forbidden, got)
			}
		}

		cmdTarget := newRootCmd()
		var targetOut bytes.Buffer
		cmdTarget.SetOut(&targetOut)
		cmdTarget.SetErr(&targetOut)
		cmdTarget.SetArgs([]string{"__complete", "--target", ""})
		if err := cmdTarget.Execute(); err != nil {
			t.Fatalf("__complete --target failed: %v", err)
		}
		for _, prof := range []string{"apt\t", "pacman\t", "dnf\t", "zypper\t", "apk\t", "apk:openrc\t"} {
			if !strings.Contains(targetOut.String(), prof) {
				t.Fatalf("expected --target completion %q, got:\n%s", prof, targetOut.String())
			}
		}

		cmdTargetInit := newRootCmd()
		var targetInitOut bytes.Buffer
		cmdTargetInit.SetOut(&targetInitOut)
		cmdTargetInit.SetErr(&targetInitOut)
		cmdTargetInit.SetArgs([]string{"__complete", "--target", "apt:"})
		if err := cmdTargetInit.Execute(); err != nil {
			t.Fatalf("__complete --target apt: failed: %v", err)
		}
		for _, sub := range []string{"apt:systemd\t", "apt:openrc\t", "apt:sysvinit\t"} {
			if !strings.Contains(targetInitOut.String(), sub) {
				t.Fatalf("expected --target subprofile completion %q, got:\n%s", sub, targetInitOut.String())
			}
		}

		// Second positional recipe argument should still suggest remaining recipes while excluding already-chosen ones.
		cmdSecond := newRootCmd()
		var secondOut bytes.Buffer
		cmdSecond.SetOut(&secondOut)
		cmdSecond.SetErr(&secondOut)
		cmdSecond.SetArgs([]string{"__complete", "costumes/colibri", ""})
		if err := cmdSecond.Execute(); err != nil {
			t.Fatalf("__complete second arg failed: %v", err)
		}
		if !strings.Contains(secondOut.String(), "de/xfce4\t") {
			t.Fatalf("expected remaining recipe 'de/xfce4' in second-arg completion, got:\n%s", secondOut.String())
		}
		if strings.Contains(secondOut.String(), "costumes/colibri\t") {
			t.Fatalf("did not expect already-selected 'costumes/colibri' in second-arg completion, got:\n%s", secondOut.String())
		}

		// Unambiguous leaf prefix ("col") completes to "colibri".
		cmdLeaf := newRootCmd()
		var leafOut bytes.Buffer
		cmdLeaf.SetOut(&leafOut)
		cmdLeaf.SetErr(&leafOut)
		cmdLeaf.SetArgs([]string{"__complete", "col"})
		if err := cmdLeaf.Execute(); err != nil {
			t.Fatalf("__complete leaf prefix failed: %v", err)
		}
		if !strings.Contains(leafOut.String(), "colibri\t") {
			t.Fatalf("expected leaf completion 'colibri', got:\n%s", leafOut.String())
		}
	})
}
