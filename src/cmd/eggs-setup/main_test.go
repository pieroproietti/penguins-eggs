package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
)

func fakePayloadFS() fstest.MapFS {
	return fstest.MapFS{
		"payload/.gitkeep": &fstest.MapFile{Data: nil},
		"payload/eggs":     &fstest.MapFile{Data: []byte("#!/bin/sh\necho eggs-bin\n"), Mode: 0755},
		"payload/chef":     &fstest.MapFile{Data: []byte("#!/bin/sh\necho chef-bin\n"), Mode: 0755},
		"payload/wizard":   &fstest.MapFile{Data: []byte("#!/bin/sh\necho wizard-bin\n"), Mode: 0755},
	}
}

func TestVersionDoesNotRequireRoot(t *testing.T) {
	env := defaultSetupEnv()
	env.geteuid = func() int { return 1000 }
	env.payloadFS = fakePayloadFS()

	var out, errOut bytes.Buffer
	code := dispatch([]string{"--version"}, env, &out, &errOut)
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d (stderr: %s)", code, errOut.String())
	}
	expectedArch := runtime.GOOS + "/" + runtime.GOARCH
	if !strings.Contains(out.String(), expectedArch) || !strings.Contains(out.String(), "complete") {
		t.Fatalf("unexpected version output: %q", out.String())
	}
}

func TestRequiresRootForInstallAndUninstall(t *testing.T) {
	env := defaultSetupEnv()
	env.geteuid = func() int { return 1000 }
	env.payloadFS = fakePayloadFS()

	for _, args := range [][]string{nil, {"--uninstall"}} {
		var out, errOut bytes.Buffer
		code := dispatch(args, env, &out, &errOut)
		if code != 1 {
			t.Fatalf("args %v: expected exit code 1 when non-root, got %d", args, code)
		}
		if !strings.Contains(errOut.String(), "sudo ./eggs-setup") {
			t.Fatalf("args %v: expected sudo hint, got %q", args, errOut.String())
		}
	}
}

func TestAtomicInstallOverwritesAndRunsCompletions(t *testing.T) {
	tmpRoot := t.TempDir()
	binDir := filepath.Join(tmpRoot, "usr/local/bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Pre-populate an existing eggs binary to verify atomic overwrite.
	oldEggs := filepath.Join(binDir, "eggs")
	if err := os.WriteFile(oldEggs, []byte("old-version"), 0755); err != nil {
		t.Fatal(err)
	}

	var invoked []string
	env := setupEnv{
		payloadFS: fakePayloadFS(),
		geteuid:   func() int { return 0 },
		getenv:    func(k string) string { return binDir },
		runCommand: func(bin string, args ...string) (string, error) {
			invoked = append(invoked, bin+" "+strings.Join(args, " "))
			// Simulate writing completion files under tmpRoot
			base := filepath.Base(bin)
			for _, rel := range []string{
				"usr/share/bash-completion/completions/" + base,
				"usr/share/zsh/vendor-completions/_" + base,
				"usr/share/fish/vendor_completions.d/" + base + ".fish",
			} {
				p := filepath.Join(tmpRoot, rel)
				if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
					return "", err
				}
				if err := os.WriteFile(p, []byte("# completion "+base), 0644); err != nil {
					return "", err
				}
			}
			return "==> Installed completion for " + base, nil
		},
		rootDir:        tmpRoot,
		defaultPrefix:  binDir,
		fallbackPrefix: filepath.Join(tmpRoot, "usr/bin"),
		goos:           "linux",
		goarch:         "amd64",
	}

	var out, errOut bytes.Buffer
	code := dispatch(nil, env, &out, &errOut)
	if code != 0 {
		t.Fatalf("install failed with code %d: %s", code, errOut.String())
	}

	// Verify all 3 binaries exist with mode 0755 and updated content, and no temp files remain.
	for _, name := range []string{"eggs", "chef", "wizard"} {
		p := filepath.Join(binDir, name)
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("missing installed binary %s: %v", p, err)
		}
		if info.Mode().Perm() != 0755 {
			t.Fatalf("binary %s permissions = %o, want 0755", name, info.Mode().Perm())
		}
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), name+"-bin") {
			t.Fatalf("unexpected content in %s: %q", name, string(data))
		}
	}

	entries, err := os.ReadDir(binDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 files in %s (no leftover temp files), got %d", binDir, len(entries))
	}

	if len(invoked) != 2 {
		t.Fatalf("expected 2 completion invocations, got %v", invoked)
	}
	if !strings.HasPrefix(invoked[0], filepath.Join(binDir, "eggs")+" completion --install") {
		t.Fatalf("unexpected first completion call: %q", invoked[0])
	}
	if !strings.HasPrefix(invoked[1], filepath.Join(binDir, "chef")+" completion --install") {
		t.Fatalf("unexpected second completion call: %q", invoked[1])
	}

	// Now test --uninstall removes binaries and all 6 completion scripts.
	out.Reset()
	errOut.Reset()
	code = dispatch([]string{"--uninstall"}, env, &out, &errOut)
	if code != 0 {
		t.Fatalf("uninstall failed with code %d: %s", code, errOut.String())
	}

	for _, name := range []string{"eggs", "chef", "wizard"} {
		p := filepath.Join(binDir, name)
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed, stat err=%v", p, err)
		}
	}
	for _, sysPath := range systemCompletionPaths {
		p := filepath.Join(tmpRoot, strings.TrimPrefix(sysPath, "/"))
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected completion %s to be removed, stat err=%v", p, err)
		}
	}
}

func TestMissingPayloadFailsCleanlyOnCleanRepo(t *testing.T) {
	tmpDir := t.TempDir()
	env := defaultSetupEnv()
	env.geteuid = func() int { return 0 }
	env.defaultPrefix = tmpDir
	env.payloadFS = fstest.MapFS{
		"payload/.gitkeep": &fstest.MapFile{Data: nil},
	}

	var out, errOut bytes.Buffer
	code := dispatch(nil, env, &out, &errOut)
	if code != 1 {
		t.Fatalf("expected code 1 on incomplete payload, got %d", code)
	}
	if !strings.Contains(errOut.String(), "incomplete payload") {
		t.Fatalf("expected clear incomplete payload error, got %q", errOut.String())
	}
}

func TestSudoSecurePathAutoSelectsUsrBinAndCleansDuplicates(t *testing.T) {
	tmpRoot := t.TempDir()
	localBin := filepath.Join(tmpRoot, "usr/local/bin")
	usrBin := filepath.Join(tmpRoot, "usr/bin")
	for _, d := range []string{localBin, usrBin} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	// Simulate stale duplicate binaries previously left in /usr/local/bin.
	for _, name := range []string{"eggs", "chef", "wizard"} {
		if err := os.WriteFile(filepath.Join(localBin, name), []byte("stale-local"), 0755); err != nil {
			t.Fatal(err)
		}
	}

	// Simulate openSUSE/Fedora sudo secure_path where /usr/local/bin is absent and /usr/bin is present.
	sudoPath := strings.Join([]string{
		filepath.Join(tmpRoot, "usr/sbin"),
		usrBin,
		filepath.Join(tmpRoot, "sbin"),
		filepath.Join(tmpRoot, "bin"),
	}, string(os.PathListSeparator))

	env := setupEnv{
		payloadFS:      fakePayloadFS(),
		geteuid:        func() int { return 0 },
		getenv:         func(k string) string { return sudoPath },
		runCommand:     func(bin string, args ...string) (string, error) { return "", nil },
		rootDir:        tmpRoot,
		defaultPrefix:  localBin,
		fallbackPrefix: usrBin,
		goos:           "linux",
		goarch:         "amd64",
	}

	var out, errOut bytes.Buffer
	code := dispatch(nil, env, &out, &errOut)
	if code != 0 {
		t.Fatalf("install failed with code %d: %s", code, errOut.String())
	}

	// Must have installed into usrBin and removed stale duplicates from localBin.
	for _, name := range []string{"eggs", "chef", "wizard"} {
		installed := filepath.Join(usrBin, name)
		data, err := os.ReadFile(installed)
		if err != nil {
			t.Fatalf("expected %s in usrBin: %v", name, err)
		}
		if !strings.Contains(string(data), name+"-bin") {
			t.Fatalf("unexpected content in %s: %q", installed, string(data))
		}
		stale := filepath.Join(localBin, name)
		if _, err := os.Stat(stale); !os.IsNotExist(err) {
			t.Fatalf("expected duplicate %s to be removed, stat err=%v", stale, err)
		}
	}

	// Reverse direction: when PATH includes localBin, installing into localBin removes duplicates from usrBin.
	env.getenv = func(k string) string { return localBin + string(os.PathListSeparator) + usrBin }
	out.Reset()
	errOut.Reset()
	code = dispatch(nil, env, &out, &errOut)
	if code != 0 {
		t.Fatalf("second install failed with code %d: %s", code, errOut.String())
	}
	for _, name := range []string{"eggs", "chef", "wizard"} {
		if _, err := os.Stat(filepath.Join(localBin, name)); err != nil {
			t.Fatalf("expected %s in localBin: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(usrBin, name)); !os.IsNotExist(err) {
			t.Fatalf("expected duplicate %s in usrBin to be removed, stat err=%v", name, err)
		}
	}

	// Re-create duplicates in both prefixes and verify --uninstall cleans both without --usr-bin.
	for _, name := range []string{"eggs", "chef", "wizard"} {
		if err := os.WriteFile(filepath.Join(usrBin, name), []byte("dup"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	out.Reset()
	errOut.Reset()
	code = dispatch([]string{"--uninstall"}, env, &out, &errOut)
	if code != 0 {
		t.Fatalf("uninstall failed with code %d: %s", code, errOut.String())
	}
	for _, dir := range []string{localBin, usrBin} {
		for _, name := range []string{"eggs", "chef", "wizard"} {
			if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
				t.Fatalf("expected %s removed from %s, stat err=%v", name, dir, err)
			}
		}
	}
}

func TestCustomPrefixDoesNotTouchStandardPrefixes(t *testing.T) {
	tmpRoot := t.TempDir()
	localBin := filepath.Join(tmpRoot, "usr/local/bin")
	usrBin := filepath.Join(tmpRoot, "usr/bin")
	customBin := filepath.Join(tmpRoot, "opt/staging/bin")
	for _, d := range []string{localBin, usrBin} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "eggs"), []byte("host-eggs"), 0755); err != nil {
			t.Fatal(err)
		}
	}

	env := setupEnv{
		payloadFS:      fakePayloadFS(),
		geteuid:        func() int { return 0 },
		getenv:         func(k string) string { return usrBin },
		runCommand:     func(bin string, args ...string) (string, error) { return "", nil },
		rootDir:        tmpRoot,
		defaultPrefix:  localBin,
		fallbackPrefix: usrBin,
		goos:           "linux",
		goarch:         "amd64",
	}

	var out, errOut bytes.Buffer
	code := dispatch([]string{"--prefix", customBin}, env, &out, &errOut)
	if code != 0 {
		t.Fatalf("custom prefix install failed with code %d: %s", code, errOut.String())
	}

	if _, err := os.Stat(filepath.Join(customBin, "eggs")); err != nil {
		t.Fatalf("expected eggs in customBin: %v", err)
	}
	for _, d := range []string{localBin, usrBin} {
		if _, err := os.Stat(filepath.Join(d, "eggs")); err != nil {
			t.Fatalf("custom --prefix must not delete %s/eggs: %v", d, err)
		}
	}
}
