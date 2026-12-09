package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDispatchSubcommands(t *testing.T) {
	if code := dispatch([]string{"version"}); code != 0 {
		t.Fatalf("dispatch(version) = %d, atteso 0", code)
	}
	if code := dispatch([]string{"--help"}); code != 0 {
		t.Fatalf("dispatch(--help) = %d, atteso 0", code)
	}
	for _, sub := range []string{"detect", "produce", "sysinstall", "prerequisites", "cleanup"} {
		if code := dispatch([]string{"help", sub}); code != 0 {
			t.Fatalf("dispatch(help %s) = %d, atteso 0", sub, code)
		}
	}
	if code := dispatch([]string{"comando-inesistente"}); code != 2 {
		t.Fatalf("dispatch(comando-inesistente) = %d, atteso 2", code)
	}
}

func TestDispatchDetectOnSimulatedRoots(t *testing.T) {
	garudaRoot := filepath.Join("..", "..", "testdata", "roots", "garuda")
	if _, err := os.Stat(garudaRoot); err != nil {
		t.Skipf("testdata non trovato in %s", garudaRoot)
	}

	if code := dispatch([]string{"detect", garudaRoot}); code != 0 {
		t.Fatalf("dispatch(detect garuda) = %d, atteso 0", code)
	}
	if code := dispatch([]string{"detect", "--root", garudaRoot}); code != 0 {
		t.Fatalf("dispatch(detect --root garuda) = %d, atteso 0", code)
	}
	// Compatibilità posizionale diretta `eggs <rootDir>`
	if code := dispatch([]string{garudaRoot}); code != 0 {
		t.Fatalf("dispatch(garudaRoot) = %d, atteso 0", code)
	}
}

func TestDispatchSysinstallDryRunWithKrill(t *testing.T) {
	squash := filepath.Join(t.TempDir(), "filesystem.squashfs")
	if err := os.WriteFile(squash, []byte("fake-squashfs"), 0644); err != nil {
		t.Fatal(err)
	}

	// Verifica sia `eggs sysinstall krill --unattended --dry-run ...`
	// sia `eggs sysinstall --unattended --dry-run ... krill`
	args1 := []string{
		"sysinstall", "krill",
		"--unattended",
		"--dry-run",
		"--device", "/dev/vda",
		"--squashfs", squash,
		"--hostname", "colibri",
	}
	if code := dispatch(args1); code != 0 {
		t.Fatalf("dispatch(sysinstall krill --unattended --dry-run) = %d, atteso 0", code)
	}

	args2 := []string{
		"sysinstall",
		"--unattended",
		"--dry-run",
		"--device", "/dev/vda",
		"--squashfs", squash,
		"krill",
	}
	if code := dispatch(args2); code != 0 {
		t.Fatalf("dispatch(sysinstall --unattended ... krill) = %d, atteso 0", code)
	}
}

func TestDispatchSysinstallFinalizeDryRun(t *testing.T) {
	garudaRoot := filepath.Join("..", "..", "testdata", "roots", "garuda")
	if _, err := os.Stat(garudaRoot); err != nil {
		t.Skipf("testdata non trovato in %s", garudaRoot)
	}

	// Simula l'invocazione esatta eseguita da Calamares shellprocess@eggs-finalizer
	args := []string{
		"sysinstall",
		"--finalize",
		"--dry-run",
		"--target-root", garudaRoot,
		"--device", "/dev/vda2",
	}
	if code := dispatch(args); code != 0 {
		t.Fatalf("dispatch(sysinstall --finalize --dry-run) = %d, atteso 0", code)
	}
}
