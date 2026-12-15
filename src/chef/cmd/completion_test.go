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

	t.Run("top-level-commands-exclude-removed-tools-and-hidden-completion", func(t *testing.T) {
		var out bytes.Buffer
		rootCmd.SetOut(&out)
		rootCmd.SetErr(&out)
		rootCmd.SetArgs([]string{"__complete", ""})
		t.Cleanup(func() {
			rootCmd.SetOut(nil)
			rootCmd.SetErr(nil)
			rootCmd.SetArgs(nil)
		})

		if err := rootCmd.Execute(); err != nil {
			t.Fatalf("__complete failed: %v", err)
		}
		got := out.String()
		for _, want := range []string{"cook\t", "export\t", "version\t"} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected top-level completion to contain %q, got:\n%s", want, got)
			}
		}
		if strings.Contains(got, "completion\t") {
			t.Fatalf("did not expect hidden 'completion' command in completion, got:\n%s", got)
		}
		if strings.Contains(got, "tools\t") {
			t.Fatalf("did not expect removed 'tools' command in completion, got:\n%s", got)
		}
	})

	t.Run("cook-recipes-and-flags", func(t *testing.T) {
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

		cmd := cookCmd()
		suggestions, _ := completeCookRecipes(cmd, nil, "")
		joined := strings.Join(suggestions, "\n")
		for _, key := range []string{"de/xfce4", "costumes/colibri"} {
			if !strings.Contains(joined, key+"\t") {
				t.Fatalf("expected recipe suggestion %q in:\n%s", key, joined)
			}
			if _, ok := resolveRecipePath(key); !ok {
				t.Fatalf("expected suggested key %q to resolve via resolveRecipePath", key)
			}
		}

		var pkgOut bytes.Buffer
		rootCmd.SetOut(&pkgOut)
		rootCmd.SetErr(&pkgOut)
		rootCmd.SetArgs([]string{"__complete", "cook", "--pkg", ""})
		t.Cleanup(func() {
			rootCmd.SetOut(nil)
			rootCmd.SetErr(nil)
			rootCmd.SetArgs(nil)
		})
		if err := rootCmd.Execute(); err != nil {
			t.Fatalf("__complete cook --pkg failed: %v", err)
		}
		for _, mgr := range []string{"apt\t", "pacman\t", "dnf\t", "zypper\t", "apk\t"} {
			if !strings.Contains(pkgOut.String(), mgr) {
				t.Fatalf("expected --pkg completion %q, got:\n%s", mgr, pkgOut.String())
			}
		}

		var famOut bytes.Buffer
		rootCmd.SetOut(&famOut)
		rootCmd.SetErr(&famOut)
		rootCmd.SetArgs([]string{"__complete", "cook", "--family", ""})
		if err := rootCmd.Execute(); err != nil {
			t.Fatalf("__complete cook --family failed: %v", err)
		}
		for _, fam := range []string{"apt\t", "debian\t", "archlinux\t", "fedora\t", "opensuse\t", "alpine\t"} {
			if !strings.Contains(famOut.String(), fam) {
				t.Fatalf("expected --family completion %q, got:\n%s", fam, famOut.String())
			}
		}
	})
}
