package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWizardCLIVersionHelpAndDryRun(t *testing.T) {
	var out, errOut bytes.Buffer

	if code := dispatch([]string{"version"}, &out, &errOut); code != 0 {
		t.Fatalf("dispatch(version) = %d, expected 0", code)
	}
	if !strings.Contains(out.String(), "penguins-wizard (wizard)") {
		t.Fatalf("unexpected version output: %q", out.String())
	}

	out.Reset()
	if code := dispatch([]string{"--help"}, &out, &errOut); code != 0 {
		t.Fatalf("dispatch(--help) = %d, expected 0", code)
	}
	if !strings.Contains(out.String(), "eggs produce") {
		t.Fatalf("expected help output focused on eggs produce: %q", out.String())
	}
	for _, removed := range []string{"install", "config", "--view", "chef"} {
		if strings.Contains(strings.ToLower(out.String()), removed) {
			t.Fatalf("help output must not contain %q:\n%s", removed, out.String())
		}
	}

	emptyDir := t.TempDir()
	fakeEggs := filepath.Join(emptyDir, "eggs")
	script := "#!/bin/sh\necho '{\"distro\":\"Debian GNU/Linux 13\",\"arch\":\"amd64\",\"has_display\":true}'\n"
	if err := os.WriteFile(fakeEggs, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", emptyDir)

	out.Reset()
	errOut.Reset()
	if code := dispatch([]string{"--dry-run"}, &out, &errOut); code != 0 {
		t.Fatalf("dispatch(--dry-run) = %d (%s)", code, errOut.String())
	}
	for _, want := range []string{"Debian GNU/Linux 13", "Desktop", "amd64", "Eggs binary:", "eggs produce"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("dry-run output missing %q:\n%s", want, out.String())
		}
	}

	// Removed legacy views and unknown arguments must be rejected with exit code 2
	for _, invalid := range [][]string{
		{"install"},
		{"config"},
		{"output"},
		{"--view", "produce"},
		{"chef"},
		{"--chef-bin", "/usr/bin/chef"},
	} {
		out.Reset()
		errOut.Reset()
		if code := dispatch(invalid, &out, &errOut); code != 2 {
			t.Fatalf("dispatch(%v) = %d, expected 2", invalid, code)
		}
	}
}
