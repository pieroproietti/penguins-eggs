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
	if !strings.Contains(out.String(), "produce") || !strings.Contains(out.String(), "install") || !strings.Contains(out.String(), "config") {
		t.Fatalf("output help incompleto: %q", out.String())
	}
	if strings.Contains(strings.ToLower(out.String()), "chef") {
		t.Fatalf("output help non deve contenere alcun riferimento a chef:\n%s", out.String())
	}

	// Verifica --dry-run su tutte le schermate supportate (solo eggs)
	emptyDir := t.TempDir()
	fakeEggs := filepath.Join(emptyDir, "eggs")
	script := "#!/bin/sh\necho '{\"distro\":\"Debian\",\"arch\":\"amd64\",\"is_live\":false}'\n"
	if err := os.WriteFile(fakeEggs, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", emptyDir)

	for _, view := range []string{"produce", "install", "config", "output"} {
		out.Reset()
		errOut.Reset()
		if code := dispatch([]string{view, "--dry-run"}, &out, &errOut); code != 0 {
			t.Fatalf("dispatch(%s --dry-run) = %d (%s)", view, code, errOut.String())
		}
		if !strings.Contains(out.String(), "Binario eggs:") {
			t.Fatalf("dry-run doveva riportare lo stato del binario eggs:\n%s", out.String())
		}
		if strings.Contains(strings.ToLower(out.String()), "chef") {
			t.Fatalf("dry-run non deve contenere riferimenti a chef:\n%s", out.String())
		}
	}

	// 'chef' e '--chef-bin' devono essere rifiutati con codice 2
	for _, invalid := range [][]string{{"chef"}, {"--view", "chef"}, {"--chef-bin", "/usr/bin/chef"}, {"vista-inesistente"}} {
		out.Reset()
		errOut.Reset()
		if code := dispatch(invalid, &out, &errOut); code != 2 {
			t.Fatalf("dispatch(%v) = %d, atteso 2", invalid, code)
		}
	}
}
