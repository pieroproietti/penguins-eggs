package ovary

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"penguins-eggs/src/sys"
)

func TestBuildSquashfsArgsInjectsAllMountpointPseudoDirsSinglePass(t *testing.T) {
	got, err := BuildSquashfsArgs(SquashfsOptions{
		LiveRoot:     "/home/eggs/liveroot",
		DestFile:     "/home/eggs/isodir/live/filesystem.squashfs",
		Algorithm:    "zstd",
		Level:        3,
		ExcludesFile: "/home/eggs/excludes.list",
	}, 4, "amd64")
	if err != nil {
		t.Fatalf("BuildSquashfsArgs failed: %v", err)
	}

	if !slices.Contains(got, "-noappend") {
		t.Fatalf("BuildSquashfsArgs must include -noappend: %v", got)
	}

	var pseudoEntries []string
	for i := 0; i < len(got)-1; i++ {
		if got[i] == "-p" {
			pseudoEntries = append(pseudoEntries, got[i+1])
		}
	}

	wantPseudo := []string{
		"dev d 0755 root root",
		"proc d 0555 root root",
		"run d 0755 root root",
		"sys d 0555 root root",
		"tmp d 1777 root root",
		"mnt d 0755 root root",
		"media d 0755 root root",
	}
	if !reflect.DeepEqual(pseudoEntries, wantPseudo) {
		t.Fatalf("pseudo entries =\n  %#v\nwant:\n  %#v", pseudoEntries, wantPseudo)
	}
}

func TestWriteSquashfsExcludeFileExcludesTopLevelMountpoints(t *testing.T) {
	workDir := filepath.Join(t.TempDir(), "eggs")
	if err := os.MkdirAll(workDir, 0755); err != nil {
		t.Fatal(err)
	}

	exPath, err := WriteSquashfsExcludeFile(workDir, sys.ModeStandard)
	if err != nil {
		t.Fatalf("WriteSquashfsExcludeFile failed: %v", err)
	}

	raw, err := os.ReadFile(exPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")

	for _, mustHave := range []string{"dev", "proc", "sys", "run", "tmp", "mnt", "media"} {
		if !slices.Contains(lines, mustHave) {
			t.Errorf("excludes.list must exclude top-level %q so -p overrides it cleanly; got:\n%s", mustHave, string(raw))
		}
	}
	for _, mustNotHave := range []string{"dev/*", "proc/*", "sys/*", "run/*", "tmp/*"} {
		if slices.Contains(lines, mustNotHave) {
			t.Errorf("excludes.list must not use %q (leaves directory/dotfiles in source scan): got:\n%s", mustNotHave, string(raw))
		}
	}
}

func TestWriteSquashfsExcludeFilePreservesSnapPackages(t *testing.T) {
	workDir := filepath.Join(t.TempDir(), "eggs")
	if err := os.MkdirAll(workDir, 0755); err != nil {
		t.Fatal(err)
	}

	exPath, err := WriteSquashfsExcludeFile(workDir, sys.ModeStandard)
	if err != nil {
		t.Fatalf("WriteSquashfsExcludeFile failed: %v", err)
	}

	raw, err := os.ReadFile(exPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")

	if !slices.Contains(lines, "var/lib/snapd/cache/*") {
		t.Errorf("excludes.list must exclude %q; got:\n%s", "var/lib/snapd/cache/*", string(raw))
	}
	for _, mustNotHave := range []string{"var/lib/snapd/*", "var/snap/*", "snap/*"} {
		if slices.Contains(lines, mustNotHave) {
			t.Errorf("excludes.list must not exclude %q so Snap packages are preserved; got:\n%s", mustNotHave, string(raw))
		}
	}
}

func TestBuildSquashfsSinglePassWithPopulatedMountpoints(t *testing.T) {
	if _, err := exec.LookPath("mksquashfs"); err != nil {
		t.Skip("mksquashfs not installed")
	}
	if _, err := exec.LookPath("unsquashfs"); err != nil {
		t.Skip("unsquashfs not installed")
	}

	workDir := filepath.Join(t.TempDir(), "eggs")
	liveRoot := filepath.Join(workDir, "liveroot")

	// Populate virtual/mountpoint directories (including /tmp/.X11-unix dot-directory)
	// and verify they are replaced by clean empty pseudo-directories in a single pass.
	writeFakeFiles(t, liveRoot, map[string]string{
		"dev/null_fake":      "device",
		"proc/1/cmdline":     "init",
		"run/systemd/notify": "socket",
		"sys/class/net/lo":   "net",
		"tmp/stale.txt":      "temp",
		"tmp/.X11-unix/X0":   "x11-dotdir",
		"mnt/usb/file.txt":   "mounted",
		"media/cdrom/readme": "disc",
		"etc/hosts":          "127.0.0.1 localhost\n",
		"usr/tmp/keep.txt":   "nested tmp must be preserved",
	})
	if err := os.MkdirAll(filepath.Join(liveRoot, "var"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/run", filepath.Join(liveRoot, "var", "run")); err != nil {
		t.Fatal(err)
	}

	excludesPath, err := WriteSquashfsExcludeFile(workDir, sys.ModeStandard)
	if err != nil {
		t.Fatalf("WriteSquashfsExcludeFile failed: %v", err)
	}

	destSquash := filepath.Join(workDir, "isodir", "live", "filesystem.squashfs")
	if err := BuildSquashfs(SquashfsOptions{
		LiveRoot:     liveRoot,
		DestFile:     destSquash,
		Algorithm:    "gzip",
		ExcludesFile: excludesPath,
	}); err != nil {
		t.Fatalf("BuildSquashfs failed: %v", err)
	}

	out, err := exec.Command("unsquashfs", "-ll", destSquash).CombinedOutput()
	if err != nil {
		t.Fatalf("unsquashfs -ll failed: %v\n%s", err, string(out))
	}
	listing := string(out)

	wantEntries := []struct {
		perm string
		path string
	}{
		{"drwxr-xr-x root/root", "squashfs-root/dev"},
		{"dr-xr-xr-x root/root", "squashfs-root/proc"},
		{"drwxr-xr-x root/root", "squashfs-root/run"},
		{"dr-xr-xr-x root/root", "squashfs-root/sys"},
		{"drwxrwxrwt root/root", "squashfs-root/tmp"},
		{"drwxr-xr-x root/root", "squashfs-root/mnt"},
		{"drwxr-xr-x root/root", "squashfs-root/media"},
	}

	lines := strings.Split(listing, "\n")
	for _, w := range wantEntries {
		found := false
		for _, line := range lines {
			if strings.HasPrefix(line, w.perm) && strings.HasSuffix(line, " "+w.path) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing expected mountpoint %q (%s) in squashfs listing:\n%s", w.path, w.perm, listing)
		}
	}

	for _, leaked := range []string{
		"squashfs-root/dev/null_fake",
		"squashfs-root/proc/1",
		"squashfs-root/run/systemd",
		"squashfs-root/sys/class",
		"squashfs-root/tmp/stale.txt",
		"squashfs-root/tmp/.X11-unix",
		"squashfs-root/mnt/usb",
		"squashfs-root/media/cdrom",
	} {
		if strings.Contains(listing, leaked) {
			t.Errorf("leaked excluded entry %q into squashfs:\n%s", leaked, listing)
		}
	}

	for _, preserved := range []string{
		"squashfs-root/etc/hosts",
		"squashfs-root/usr/tmp/keep.txt",
		"squashfs-root/var/run -> /run",
	} {
		if !strings.Contains(listing, preserved) {
			t.Errorf("expected %q to be preserved in squashfs:\n%s", preserved, listing)
		}
	}
}
