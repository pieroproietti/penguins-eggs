package main

import (
	"bytes"
	"errors"
	"io"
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

	for _, args := range [][]string{nil, {"--uninstall"}, {"--purge"}} {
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
			if len(args) > 0 && args[0] == "completion" {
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
			}
			return "==> Checked prerequisites", nil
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

	if len(invoked) != 3 {
		t.Fatalf("expected 3 invocations (2 completions + 1 prerequisites), got %v", invoked)
	}
	if !strings.HasPrefix(invoked[0], filepath.Join(binDir, "eggs")+" completion --install") {
		t.Fatalf("unexpected first completion call: %q", invoked[0])
	}
	if !strings.HasPrefix(invoked[1], filepath.Join(binDir, "chef")+" completion --install") {
		t.Fatalf("unexpected second completion call: %q", invoked[1])
	}
	if !strings.HasPrefix(invoked[2], filepath.Join(binDir, "eggs")+" prerequisites") {
		t.Fatalf("unexpected prerequisites call: %q", invoked[2])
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

func TestPrerequisitesFlagsAndNonBlockingWarning(t *testing.T) {
	tmpRoot := t.TempDir()
	binDir := filepath.Join(tmpRoot, "usr/local/bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}

	var interactiveCalls []string
	var interactiveErr error
	var capturedInput string

	makeEnv := func(stdinText string) setupEnv {
		return setupEnv{
			payloadFS:  fakePayloadFS(),
			geteuid:    func() int { return 0 },
			getenv:     func(k string) string { return binDir },
			runCommand: func(bin string, args ...string) (string, error) { return "", nil },
			runInteractive: func(in io.Reader, out, errOut io.Writer, bin string, args ...string) error {
				interactiveCalls = append(interactiveCalls, bin+" "+strings.Join(args, " "))
				if in != nil {
					b, _ := io.ReadAll(in)
					capturedInput = string(b)
				}
				return interactiveErr
			},
			stdin:          strings.NewReader(stdinText),
			rootDir:        "/",
			defaultPrefix:  binDir,
			fallbackPrefix: filepath.Join(tmpRoot, "usr/bin"),
			goos:           "linux",
			goarch:         "amd64",
		}
	}

	// 1. Default interactive call passes stdin through without -y.
	var out, errOut bytes.Buffer
	code := dispatch(nil, makeEnv("y\n"), &out, &errOut)
	if code != 0 {
		t.Fatalf("default install failed with code %d: %s", code, errOut.String())
	}
	wantDefault := filepath.Join(binDir, "eggs") + " prerequisites"
	if len(interactiveCalls) != 1 || interactiveCalls[0] != wantDefault {
		t.Fatalf("expected interactive call %q, got %v", wantDefault, interactiveCalls)
	}
	if capturedInput != "y\n" {
		t.Fatalf("expected stdin %q forwarded, got %q", "y\n", capturedInput)
	}

	// 2. -y and --yes forward -y to eggs prerequisites.
	for _, flagArg := range []string{"-y", "--yes"} {
		interactiveCalls = nil
		out.Reset()
		errOut.Reset()
		code = dispatch([]string{flagArg}, makeEnv(""), &out, &errOut)
		if code != 0 {
			t.Fatalf("%s install failed with code %d: %s", flagArg, code, errOut.String())
		}
		wantYes := filepath.Join(binDir, "eggs") + " prerequisites -y"
		if len(interactiveCalls) != 1 || interactiveCalls[0] != wantYes {
			t.Fatalf("flag %s: expected %q, got %v", flagArg, wantYes, interactiveCalls)
		}
	}

	// 3. --no-prerequisites skips eggs prerequisites completely.
	interactiveCalls = nil
	out.Reset()
	errOut.Reset()
	code = dispatch([]string{"--no-prerequisites"}, makeEnv(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("--no-prerequisites install failed with code %d: %s", code, errOut.String())
	}
	if len(interactiveCalls) != 0 {
		t.Fatalf("expected no prerequisites call with --no-prerequisites, got %v", interactiveCalls)
	}
	if !strings.Contains(out.String(), "--no-prerequisites") {
		t.Fatalf("expected skip notice in stdout, got %q", out.String())
	}

	// 4. Decline or offline error is a non-blocking warning (exit code 0, binaries stay installed).
	interactiveCalls = nil
	interactiveErr = errors.New("prerequisite installation canceled by user")
	out.Reset()
	errOut.Reset()
	code = dispatch(nil, makeEnv("n\n"), &out, &errOut)
	if code != 0 {
		t.Fatalf("expected non-blocking exit code 0 on prerequisites failure, got %d (stderr: %s)", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "[WARN]") || !strings.Contains(errOut.String(), "prerequisites") {
		t.Fatalf("expected non-blocking [WARN] in stderr, got %q", errOut.String())
	}
	for _, name := range []string{"eggs", "chef", "wizard"} {
		if _, err := os.Stat(filepath.Join(binDir, name)); err != nil {
			t.Fatalf("expected binary %s to remain installed after prerequisites warning: %v", name, err)
		}
	}
}

func TestUninstallKeepsConfigWithHintAndPurgeRemovesIt(t *testing.T) {
	tmpRoot := t.TempDir()
	binDir := filepath.Join(tmpRoot, "usr/local/bin")
	etcDir := filepath.Join(tmpRoot, "etc/penguins-eggs.d")
	customYAML := filepath.Join(etcDir, "custom.yaml")
	if err := os.MkdirAll(etcDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(customYAML, []byte("anonymous: true\n"), 0644); err != nil {
		t.Fatal(err)
	}

	env := setupEnv{
		payloadFS:      fakePayloadFS(),
		geteuid:        func() int { return 0 },
		getenv:         func(k string) string { return binDir },
		runCommand:     func(bin string, args ...string) (string, error) { return "", nil },
		rootDir:        tmpRoot,
		defaultPrefix:  binDir,
		fallbackPrefix: filepath.Join(tmpRoot, "usr/bin"),
		goos:           "linux",
		goarch:         "amd64",
	}

	// Install first.
	var out, errOut bytes.Buffer
	if code := dispatch([]string{"--no-prerequisites"}, env, &out, &errOut); code != 0 {
		t.Fatalf("install failed: %d (%s)", code, errOut.String())
	}

	// 1. --uninstall removes binaries, preserves /etc/penguins-eggs.d, and prints --purge hint.
	out.Reset()
	errOut.Reset()
	if code := dispatch([]string{"--uninstall"}, env, &out, &errOut); code != 0 {
		t.Fatalf("--uninstall failed: %d (%s)", code, errOut.String())
	}
	if _, err := os.Stat(customYAML); err != nil {
		t.Fatalf("expected --uninstall to preserve %s: %v", customYAML, err)
	}
	if !strings.Contains(out.String(), "[KEPT]") || !strings.Contains(out.String(), "--purge") {
		t.Fatalf("expected [KEPT] and --purge hint in stdout, got %q", out.String())
	}

	// Re-install to verify standalone --purge removes binaries + /etc/penguins-eggs.d.
	out.Reset()
	errOut.Reset()
	if code := dispatch([]string{"--no-prerequisites"}, env, &out, &errOut); code != 0 {
		t.Fatalf("re-install failed: %d (%s)", code, errOut.String())
	}

	// 2. --purge removes binaries, completions, and /etc/penguins-eggs.d.
	out.Reset()
	errOut.Reset()
	if code := dispatch([]string{"--purge"}, env, &out, &errOut); code != 0 {
		t.Fatalf("--purge failed: %d (%s)", code, errOut.String())
	}
	for _, name := range []string{"eggs", "chef", "wizard"} {
		if _, err := os.Stat(filepath.Join(binDir, name)); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed on --purge, stat err=%v", name, err)
		}
	}
	if _, err := os.Stat(etcDir); !os.IsNotExist(err) {
		t.Fatalf("expected %s purged, stat err=%v", etcDir, err)
	}
	if !strings.Contains(out.String(), "[PURGED]") {
		t.Fatalf("expected [PURGED] in stdout, got %q", out.String())
	}

	// 3. Re-running --purge when /etc/penguins-eggs.d is already absent is idempotent.
	out.Reset()
	errOut.Reset()
	if code := dispatch([]string{"--purge"}, env, &out, &errOut); code != 0 {
		t.Fatalf("idempotent --purge failed: %d (%s)", code, errOut.String())
	}
	if !strings.Contains(out.String(), "[ABSENT] "+etcDir) {
		t.Fatalf("expected [ABSENT] for %s, got %q", etcDir, out.String())
	}
}

func TestUninstallRemovesChefCachesSafely(t *testing.T) {
	tmpRoot := t.TempDir()
	binDir := filepath.Join(tmpRoot, "usr/local/bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}

	// 1. /root/.chef and /home/artisan/.chef directories
	rootChef := filepath.Join(tmpRoot, "root/.chef")
	userChef := filepath.Join(tmpRoot, "home/artisan/.chef")
	// 2. Custom home in /etc/passwd (/var/home/ostreeuser/.chef)
	customChef := filepath.Join(tmpRoot, "var/home/ostreeuser/.chef")
	for _, d := range []string{rootChef, userChef, customChef} {
		if err := os.MkdirAll(filepath.Join(d, "src/chef/recipes"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "src/chef/recipes/colibri.yaml"), []byte("name: colibri\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	// 3. Symlinked ~/.chef -> external repo must only remove the symlink, NOT the target repo!
	devRepo := filepath.Join(tmpRoot, "srv/dev-repo")
	devRepoFile := filepath.Join(devRepo, "important.yaml")
	if err := os.MkdirAll(devRepo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(devRepoFile, []byte("keep-me\n"), 0644); err != nil {
		t.Fatal(err)
	}
	devHome := filepath.Join(tmpRoot, "home/devuser")
	if err := os.MkdirAll(devHome, 0755); err != nil {
		t.Fatal(err)
	}
	symlinkChef := filepath.Join(devHome, ".chef")
	if err := os.Symlink(devRepo, symlinkChef); err != nil {
		t.Fatal(err)
	}

	// Populate <tmpRoot>/etc/passwd with custom home user + a system nologin user (which should be ignored).
	etcDir := filepath.Join(tmpRoot, "etc")
	if err := os.MkdirAll(etcDir, 0755); err != nil {
		t.Fatal(err)
	}
	passwdContent := strings.Join([]string{
		"root:x:0:0:root:/root:/bin/bash",
		"nobody:x:65534:65534:nobody:/nonexistent:/usr/sbin/nologin",
		"ostreeuser:x:1001:1001:Ostree:/var/home/ostreeuser:/bin/zsh",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(etcDir, "passwd"), []byte(passwdContent), 0644); err != nil {
		t.Fatal(err)
	}

	env := setupEnv{
		payloadFS:      fakePayloadFS(),
		geteuid:        func() int { return 0 },
		getenv:         func(k string) string { return binDir },
		runCommand:     func(bin string, args ...string) (string, error) { return "", nil },
		rootDir:        tmpRoot,
		defaultPrefix:  binDir,
		fallbackPrefix: filepath.Join(tmpRoot, "usr/bin"),
		goos:           "linux",
		goarch:         "amd64",
	}

	var out, errOut bytes.Buffer
	if code := dispatch([]string{"--uninstall"}, env, &out, &errOut); code != 0 {
		t.Fatalf("--uninstall failed: %d (%s)", code, errOut.String())
	}

	for _, removedPath := range []string{rootChef, userChef, customChef, symlinkChef} {
		if _, err := os.Lstat(removedPath); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed by --uninstall, lstat err=%v", removedPath, err)
		}
		if !strings.Contains(out.String(), "[REMOVED] "+removedPath) {
			t.Fatalf("expected [REMOVED] %s in stdout, got:\n%s", removedPath, out.String())
		}
	}

	// Verify symlink target repo was NOT touched.
	if _, err := os.Stat(devRepoFile); err != nil {
		t.Fatalf("symlink target %s must remain intact: %v", devRepoFile, err)
	}
}
