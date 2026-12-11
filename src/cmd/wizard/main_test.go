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
	if !strings.Contains(out.String(), "produce") || !strings.Contains(out.String(), "chef") {
		t.Fatalf("output help incompleto: %q", out.String())
	}

	// Verifica --dry-run senza chef installato nel PATH
	emptyDir := t.TempDir()
	fakeEggs := filepath.Join(emptyDir, "eggs")
	script := "#!/bin/sh\necho '{\"distro\":\"Debian\",\"arch\":\"amd64\",\"is_live\":false}'\n"
	if err := os.WriteFile(fakeEggs, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", emptyDir)

	for _, view := range []string{"produce", "install", "chef", "config"} {
		out.Reset()
		errOut.Reset()
		if code := dispatch([]string{view, "--dry-run"}, &out, &errOut); code != 0 {
			t.Fatalf("dispatch(%s --dry-run) = %d (%s)", view, code, errOut.String())
		}
		if !strings.Contains(out.String(), "chef:    non installato") {
			t.Fatalf("dry-run doveva riportare chef non installato:\n%s", out.String())
		}
	}

	out.Reset()
	errOut.Reset()
	if code := dispatch([]string{"vista-inesistente"}, &out, &errOut); code != 2 {
		t.Fatalf("dispatch(vista-inesistente) = %d, atteso 2", code)
	}
}
