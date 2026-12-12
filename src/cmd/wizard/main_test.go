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
		t.Fatalf("dispatch(version) = %d, atteso 0", code)
	}
	if !strings.Contains(out.String(), "penguins-wizard (wizard)") {
		t.Fatalf("output version inatteso: %q", out.String())
	}

	out.Reset()
	if code := dispatch([]string{"--help"}, &out, &errOut); code != 0 {
		t.Fatalf("dispatch(--help) = %d, atteso 0", code)
	}
	if !strings.Contains(out.String(), "eggs produce") {
		t.Fatalf("output help atteso focalizzato su eggs produce: %q", out.String())
	}
	for _, removed := range []string{"install", "config", "--view", "chef"} {
		if strings.Contains(strings.ToLower(out.String()), removed) {
			t.Fatalf("output help non deve contenere %q:\n%s", removed, out.String())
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
	for _, want := range []string{"Debian GNU/Linux 13", "Desktop", "amd64", "Binario eggs:", "eggs produce"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("dry-run privo di %q:\n%s", want, out.String())
		}
	}

	// Le vecchie viste rimosse e argomenti sconosciuti devono essere rifiutati con codice 2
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
			t.Fatalf("dispatch(%v) = %d, atteso 2", invalid, code)
		}
	}
}
