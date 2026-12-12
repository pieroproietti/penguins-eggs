package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChefCompletionGenerateAndInstall(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run("generate-"+shell, func(t *testing.T) {
			var out bytes.Buffer
			rootCmd.SetOut(&out)
			rootCmd.SetErr(&out)
			rootCmd.SetArgs([]string{"completion", shell})
			t.Cleanup(func() {
				rootCmd.SetOut(nil)
				rootCmd.SetErr(nil)
				rootCmd.SetArgs(nil)
			})

			if err := rootCmd.Execute(); err != nil {
				t.Fatalf("completion %s failed: %v", shell, err)
			}
			if !strings.Contains(out.String(), "chef") {
				t.Fatalf("expected completion script for %s to mention chef, got %q", shell, out.String())
			}
		})
	}

	t.Run("install-custom-root", func(t *testing.T) {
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
}
