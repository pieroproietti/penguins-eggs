package sys

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestValidateWorkDir(t *testing.T) {
	invalid := []string{
		"", "   ", "/", "///", ".", "relative/path", "../eggs",
		"/home", "/var", "/tmp", "/var/tmp", "/opt", "/srv", "/mnt", "/media", "/root", "/run",
		"/etc", "/etc/penguins-eggs.d", "/usr", "/usr/local/eggs", "/boot", "/boot/efi",
		"/bin", "/sbin", "/lib", "/lib64", "/dev/shm", "/proc/1", "/sys/fs",
		"/home/eggs\nevil",
	}
	for _, p := range invalid {
		if _, err := ValidateWorkDir(p); err == nil {
			t.Errorf("ValidateWorkDir(%q) should have failed but returned nil", p)
		}
	}

	// Symlink inside a valid parent pointing to "/" or "/home" must also be rejected
	tmpBase := t.TempDir()
	symRoot := filepath.Join(tmpBase, "link-to-root")
	if err := os.Symlink("/", symRoot); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateWorkDir(symRoot); err == nil {
		t.Errorf("ValidateWorkDir(%q -> /) should have failed", symRoot)
	}
	symHome := filepath.Join(tmpBase, "link-to-home")
	if err := os.Symlink("/home", symHome); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateWorkDir(symHome); err == nil {
		t.Errorf("ValidateWorkDir(%q -> /home) should have failed", symHome)
	}

	got, err := ValidateWorkDir("/home/eggs/build/../")
	if err != nil {
		t.Fatalf("valid ValidateWorkDir failed: %v", err)
	}
	if got != "/home/eggs" {
		t.Errorf("got %q, expected %q", got, "/home/eggs")
	}

	// Verify OverlayFS option escaping for paths containing ':', ',', or '\'
	rawOvl := `/home/eggs:v1,test\dir/upper`
	wantOvl := `/home/eggs\:v1\,test\\dir/upper`
	if gotEsc := EscapeOverlayOptionPath(rawOvl); gotEsc != wantOvl {
		t.Errorf("EscapeOverlayOptionPath(%q) = %q, want %q", rawOvl, gotEsc, wantOvl)
	}
}

func TestParseWorkDirMounts(t *testing.T) {
	procMountsSample := strings.Join([]string{
		"/dev/nvme0n1p2 / ext4 rw,relatime 0 0",
		"/dev/nvme0n1p3 /home ext4 rw,relatime 0 0",
		"tmpfs /home/eggs-backup/tmp tmpfs rw 0 0",
		"/dev/nvme0n1p3 /home/eggs/liveroot ext4 rw 0 0",
		"/dev/nvme0n1p3 /home/eggs/liveroot ext4 rw 0 0",
		"/dev/nvme0n1p2 /home/eggs/.overlay/lowerdir/usr ext4 rw 0 0",
		"overlay /home/eggs/liveroot/usr overlay rw 0 0",
		"proc /home/eggs/liveroot/proc proc rw 0 0",
		"tmpfs /home/eggs/my\\040mount\\040path tmpfs rw 0 0",
	}, "\n")

	mounts, err := parseWorkDirMounts(strings.NewReader(procMountsSample), "/home/eggs")
	if err != nil {
		t.Fatalf("parseWorkDirMounts failed: %v", err)
	}

	// Verify exclusion of "/", "/home", and the false prefix "/home/eggs-backup/tmp"
	for _, m := range mounts {
		if strings.HasPrefix(m, "/home/eggs-backup") || m == "/" || m == "/home" {
			t.Fatalf("unrelated mount erroneously included: %s", m)
		}
	}

	expected := []string{
		"/home/eggs/.overlay/lowerdir/usr", // len 32
		"/home/eggs/my mount path",         // len 24 (decoded from \040)
		"/home/eggs/liveroot/proc",         // len 24
		"/home/eggs/liveroot/usr",          // len 23
		"/home/eggs/liveroot",              // len 19 (self-bind #2)
		"/home/eggs/liveroot",              // len 19 (self-bind #1)
	}

	if !reflect.DeepEqual(mounts, expected) {
		t.Errorf("incorrect mount order:\ngot:  %#v\nwant: %#v", mounts, expected)
	}
}

func TestEternitGuardCloseIdempotent(t *testing.T) {
	tmp := t.TempDir()
	var hookOrder []string
	RegisterEternitCleanup("luks-1", func() { hookOrder = append(hookOrder, "luks-1") })
	RegisterEternitCleanup("luks-2", func() { hookOrder = append(hookOrder, "luks-2") })

	guard, err := StartEternitGuard(tmp)
	if err != nil {
		t.Fatalf("StartEternitGuard failed: %v", err)
	}
	if err := guard.Close(); err != nil {
		t.Fatalf("first Close() failed: %v", err)
	}
	if err := guard.Close(); err != nil {
		t.Fatalf("second Close() (idempotency) failed: %v", err)
	}
	// Registered emergency LUKS/temp hooks must run once in LIFO order
	if !reflect.DeepEqual(hookOrder, []string{"luks-2", "luks-1"}) {
		t.Fatalf("registered Eternit cleanup hooks ran in order %v, want [luks-2 luks-1]", hookOrder)
	}
}

func TestCopyTreePreservingSymlinks(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src")
	dst := filepath.Join(t.TempDir(), "dst")

	if err := os.MkdirAll(filepath.Join(src, "conf"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "conf", "hostname"), []byte("eggs\n"), 0640); err != nil {
		t.Fatal(err)
	}
	// Relative symlink even to a non-existent target (typical in /etc)
	if err := os.Symlink("../usr/share/zoneinfo/UTC", filepath.Join(src, "localtime")); err != nil {
		t.Fatal(err)
	}

	if err := CopyTreePreserving(src, dst); err != nil {
		t.Fatalf("CopyTreePreserving failed: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dst, "conf", "hostname"))
	if err != nil || string(data) != "eggs\n" {
		t.Fatalf("invalid copied file content: %q (%v)", string(data), err)
	}

	linkTarget, err := os.Readlink(filepath.Join(dst, "localtime"))
	if err != nil {
		t.Fatalf("symlink not preserved: %v", err)
	}
	if linkTarget != "../usr/share/zoneinfo/UTC" {
		t.Errorf("symlink target = %q, expected %q", linkTarget, "../usr/share/zoneinfo/UTC")
	}
}

func TestCopyTreePreservingEphemeralAndMissingFiles(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "etc")
	dst := filepath.Join(base, "dst-etc")

	if err := os.MkdirAll(filepath.Join(src, "resolvconf", "resolv.conf.d"), 0755); err != nil {
		t.Fatal(err)
	}
	// Legitimate files and directories that must be copied
	mustKeep := map[string]string{
		"hostname":                      "openeuler\n",
		"resolv.conf":                   "nameserver 1.1.1.1\n",
		"resolvconf.conf":               "name_servers=127.0.0.1\n",
		"resolvconf/resolv.conf.d/head": "# static header\n",
	}
	for rel, content := range mustKeep {
		if err := os.WriteFile(filepath.Join(src, rel), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	// Ephemeral resolver tempfiles that must be explicitly skipped
	ephemeral := []string{
		"resolv.conf.8NDM03",
		"resolv.conf.dhclient-new.4242",
		".resolv.conf.NetworkManager",
		".#resolv.conf0123456789abcdef",
		"resolv.conf~",
	}
	for _, name := range ephemeral {
		if err := os.WriteFile(filepath.Join(src, name), []byte("transient\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	if err := CopyTreePreserving(src, dst); err != nil {
		t.Fatalf("CopyTreePreserving failed: %v", err)
	}

	for rel, want := range mustKeep {
		got, err := os.ReadFile(filepath.Join(dst, rel))
		if err != nil {
			t.Fatalf("expected %s to be copied, got error: %v", rel, err)
		}
		if string(got) != want {
			t.Errorf("copied %s = %q, want %q", rel, string(got), want)
		}
	}
	for _, name := range ephemeral {
		if _, err := os.Lstat(filepath.Join(dst, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("ephemeral resolver file %q should have been excluded, got err=%v", name, err)
		}
	}

	// Vanished single entry (ENOENT on Lstat) must be skipped without error
	vanishedDst := filepath.Join(base, "vanished-out")
	if err := copyEntryPreserving(filepath.Join(src, "resolv.conf.VANISHED"), vanishedDst); err != nil {
		t.Fatalf("copyEntryPreserving on vanished source returned unexpected error: %v", err)
	}
	if _, err := os.Lstat(vanishedDst); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("vanished entry should not create destination file, got err=%v", err)
	}

	// Non-existent root srcDir itself must still return os.ErrNotExist
	if err := CopyTreePreserving(filepath.Join(base, "no-such-root"), filepath.Join(base, "out")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("CopyTreePreserving on missing root dir = %v, want os.ErrNotExist", err)
	}

	// Concurrent atomic file/symlink/directory churn simulating NetworkManager / daemon activity in /etc
	stopCh := make(chan struct{})
	var wg sync.WaitGroup
	for worker := 0; worker < 3; worker++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stopCh:
					return
				default:
				}
				tmpFile := filepath.Join(src, fmt.Sprintf("atomic-%d-%d.tmp", id, i%8))
				finalFile := filepath.Join(src, fmt.Sprintf("state-%d.conf", id))
				_ = os.WriteFile(tmpFile, []byte("transient-data\n"), 0644)
				if i%2 == 0 {
					_ = os.Rename(tmpFile, finalFile)
					_ = os.Remove(finalFile)
				} else {
					_ = os.Remove(tmpFile)
				}
				tmpLink := filepath.Join(src, fmt.Sprintf("link-%d-%d.tmp", id, i%8))
				_ = os.Symlink("/run/NetworkManager/resolv.conf", tmpLink)
				_ = os.Remove(tmpLink)
			}
		}(worker)
	}

	var copyErr error
	for iter := 0; iter < 30; iter++ {
		iterDst := filepath.Join(base, fmt.Sprintf("race-dst-%d", iter))
		if err := CopyTreePreserving(src, iterDst); err != nil {
			copyErr = err
			break
		}
		if got, err := os.ReadFile(filepath.Join(iterDst, "hostname")); err != nil || string(got) != "openeuler\n" {
			copyErr = fmt.Errorf("iter %d missing/corrupt hostname: %q (%v)", iter, string(got), err)
			break
		}
	}
	close(stopCh)
	wg.Wait()

	if copyErr != nil {
		t.Fatalf("CopyTreePreserving failed under concurrent ephemeral file churn: %v", copyErr)
	}
}

func TestCryptSHA512GlibcVector(t *testing.T) {
	// Official Ulrich Drepper specification test vector (glibc crypt SHA-512, 5000 rounds)
	got := CryptSHA512("Hello world!", "saltstring")
	want := "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"
	if got != want {
		t.Fatalf("CryptSHA512 does not match glibc vector:\ngot:  %s\nwant: %s", got, want)
	}
}

func TestHashShadowPasswordAndPosixUsername(t *testing.T) {
	// 1. Plaintext passwords starting with '$' MUST be hashed (not passed through verbatim!)
	for _, plain := range []string{"$uperSecret1!", "$", "$6$short", "$9$notreal$abcdef", "$y$bad"} {
		hashed, err := HashShadowPassword(plain)
		if err != nil {
			t.Fatalf("HashShadowPassword(%q) unexpected error: %v", plain, err)
		}
		if hashed == plain || !strings.HasPrefix(hashed, "$6$") || !IsShadowPasswordHash(hashed) {
			t.Fatalf("HashShadowPassword(%q) did not produce a valid $6$ hash: got %q", plain, hashed)
		}
	}

	// 2. Real recognized crypt(3) hashes must be preserved unchanged
	validHashes := []string{
		"$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1",
		"$6$rounds=5000$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1",
		"$5$saltstring$5B8vYYiY.CVt1RlTTf8KbXBH3hsxY/GNooZaBBGWEc5",
		"$2b$12$R9h/cIPz0gi.URNNX3kh2OPST9/PgBkqquzi.Ss7KIUgO2t0jWMUW",
		"$y$j9T$F5Jx5fExr515/g3s2p7.N.$8f7A2B1C3D4E5F6G7H8I9J0K1L2M3N4O5P6Q7R8S9T0",
		"$1$deadbeef$0Huu6KHrKLVWfqa4WljDE0",
	}
	for _, vh := range validHashes {
		if !IsShadowPasswordHash(vh) {
			t.Errorf("IsShadowPasswordHash(%q) = false, want true", vh)
		}
		got, err := HashShadowPassword(vh)
		if err != nil || got != vh {
			t.Errorf("HashShadowPassword(validHash) = (%q, %v), want (%q, nil)", got, err, vh)
		}
	}

	// 3. Control characters in password must error
	if _, err := HashShadowPassword("bad\npass"); err == nil {
		t.Error("expected error for newline in password")
	}

	// 4. POSIX username validation
	for _, okUser := range []string{"live", "artisan", "_builder", "penguin-01", "a_b-c9"} {
		if err := ValidatePosixUsername(okUser); err != nil {
			t.Errorf("ValidatePosixUsername(%q) failed unexpectedly: %v", okUser, err)
		}
	}
	for _, badUser := range []string{
		"", "root", "nobody", "daemon", "sshd",
		"../root", "live/../../etc", "-flag", "9user", "UpperCase",
		"user:name", "user name", "a\nb", strings.Repeat("a", 33),
	} {
		if err := ValidatePosixUsername(badUser); err == nil {
			t.Errorf("ValidatePosixUsername(%q) should have failed", badUser)
		}
	}
}

func TestCompareKernelVersionsOrdering(t *testing.T) {
	ordered := []string{
		"5.15.0-9-generic",
		"5.15.0-101-generic",
		"6.9.12-amd64",
		"6.12-amd64",
		"6.12.0-rc2",
		"6.12.0-rc10",
		"6.12.0",
		"6.12.0-1-amd64",
		"6.12.4-arch1-1",
		"6.12.11-arch1-1",
		"6.12.57-amd64",
	}
	for i := 0; i < len(ordered)-1; i++ {
		a, b := ordered[i], ordered[i+1]
		if cmp := CompareKernelVersions(a, b); cmp >= 0 {
			t.Errorf("CompareKernelVersions(%q, %q) = %d, want < 0", a, b, cmp)
		}
		if cmp := CompareKernelVersions(b, a); cmp <= 0 {
			t.Errorf("CompareKernelVersions(%q, %q) = %d, want > 0", b, a, cmp)
		}
	}

	// Verify DetectKernel selects 6.12.57 over 6.9.12 (where lexicographic sort picked 6.9.12!)
	root := t.TempDir()
	for _, kv := range []string{"6.9.12-deb13-amd64", "6.12.57-deb13-amd64", "5.15.0-9-generic", "5.15.0-101-generic"} {
		if err := os.MkdirAll(filepath.Join(root, "lib/modules", kv), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, "boot"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "boot", "vmlinuz-"+kv), []byte("kernel-"+kv), 0644); err != nil {
			t.Fatal(err)
		}
	}
	info, err := DetectKernel(root)
	if err != nil {
		t.Fatalf("DetectKernel failed: %v", err)
	}
	if info.Version != "6.12.57-deb13-amd64" {
		t.Fatalf("DetectKernel picked %q, want %q", info.Version, "6.12.57-deb13-amd64")
	}
}

func TestResolveSystemBinAndBuildCmdMinimalSuPath(t *testing.T) {
	// Simulate a minimal `su` session whose PATH lacks /usr/sbin and /sbin
	t.Setenv("PATH", "/nonexistent-dir")
	for _, sbinTool := range []string{"chroot", "sh"} {
		resolved, err := ResolveSystemBin(sbinTool)
		if err != nil || !filepath.IsAbs(resolved) {
			t.Fatalf("ResolveSystemBin(%q) with stripped PATH failed: (%q, %v)", sbinTool, resolved, err)
		}
	}
	cmd := BuildCmd("/", "sh", "-c", "exit 0")
	if err := cmd.Run(); err != nil {
		t.Fatalf("BuildCmd with stripped PATH failed to execute sh: %v", err)
	}
}

func TestParseProcMountsEscapesAndCentralizedRealUser(t *testing.T) {
	sample := "/dev/sda2 /mnt/my\\040usb\\040stick btrfs rw,subvol=/@ 0 0\n"
	entries, err := ParseProcMounts(strings.NewReader(sample))
	if err != nil || len(entries) != 1 {
		t.Fatalf("ParseProcMounts failed: entries=%v err=%v", entries, err)
	}
	if entries[0].MountPoint != "/mnt/my usb stick" || entries[0].FsType != "btrfs" {
		t.Fatalf("unexpected decoded mount entry: %+v", entries[0])
	}
}

func TestDetectKernelSimulated(t *testing.T) {
	root := t.TempDir()
	kver := "6.12.99-deb13-amd64"
	if err := os.MkdirAll(filepath.Join(root, "lib/modules", kver), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "boot"), 0755); err != nil {
		t.Fatal(err)
	}
	vmlinuz := filepath.Join(root, "boot", "vmlinuz-"+kver)
	if err := os.WriteFile(vmlinuz, []byte("fake-kernel"), 0644); err != nil {
		t.Fatal(err)
	}

	info, err := DetectKernel(root)
	if err != nil {
		t.Fatalf("DetectKernel failed: %v", err)
	}
	if info.Version != kver || info.VmlinuzPath != vmlinuz {
		t.Errorf("DetectKernel = %+v, expected version=%s path=%s", info, kver, vmlinuz)
	}

	// Alpine Linux: /lib/modules/6.12.13-0-lts must resolve /boot/vmlinuz-lts even when vmlinuz-virt is present
	alpRoot := t.TempDir()
	alpKver := "6.12.13-0-lts"
	if err := os.MkdirAll(filepath.Join(alpRoot, "lib/modules", alpKver), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(alpRoot, "boot"), 0755); err != nil {
		t.Fatal(err)
	}
	vmlinuzLts := filepath.Join(alpRoot, "boot", "vmlinuz-lts")
	vmlinuzVirt := filepath.Join(alpRoot, "boot", "vmlinuz-virt")
	if err := os.WriteFile(vmlinuzLts, []byte("alpine-lts"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vmlinuzVirt, []byte("alpine-virt"), 0644); err != nil {
		t.Fatal(err)
	}
	alpInfo, err := DetectKernel(alpRoot)
	if err != nil {
		t.Fatalf("DetectKernel(alpine) failed: %v", err)
	}
	if alpInfo.Version != alpKver || alpInfo.VmlinuzPath != vmlinuzLts {
		t.Errorf("DetectKernel(alpine) = %+v, expected version=%s path=%s", alpInfo, alpKver, vmlinuzLts)
	}
	if !alpInfo.SquashfsZstd || alpInfo.SquashfsZstdKnown || alpInfo.RecommendedCompression() != "zstd" {
		t.Errorf("DetectKernel(synthetic without config) should default to SquashfsZstd=true, known=false: %+v", alpInfo)
	}
}

func TestDetectKernelSquashfsZstd(t *testing.T) {
	// 1. Kernel with CONFIG_SQUASHFS_ZSTD=y in /boot/config-<kver>
	zstdRoot := t.TempDir()
	kver := "6.12.57+deb13-amd64"
	if err := os.MkdirAll(filepath.Join(zstdRoot, "lib/modules", kver), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(zstdRoot, "boot"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(zstdRoot, "boot", "vmlinuz-"+kver), []byte("vmlinuz"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(zstdRoot, "boot", "config-"+kver), []byte("CONFIG_SQUASHFS=m\nCONFIG_SQUASHFS_XZ=y\nCONFIG_SQUASHFS_ZSTD=y\n"), 0644); err != nil {
		t.Fatal(err)
	}

	info, err := DetectKernel(zstdRoot)
	if err != nil {
		t.Fatalf("DetectKernel(zstdRoot) failed: %v", err)
	}
	if !info.SquashfsZstd || !info.SquashfsZstdKnown || info.RecommendedCompression() != "zstd" {
		t.Fatalf("expected SquashfsZstd=true known=true zstd, got %+v", info)
	}
	if got := RecommendedSquashfsCompression(zstdRoot); got != "zstd" {
		t.Fatalf("RecommendedSquashfsCompression(zstdRoot) = %q, expected zstd", got)
	}

	// 2. Kernel without CONFIG_SQUASHFS_ZSTD (e.g. openEuler: # CONFIG_SQUASHFS_ZSTD is not set)
	noZstdRoot := t.TempDir()
	oeKver := "6.6.0-72.0.0.76.oe2403sp1.x86_64"
	if err := os.MkdirAll(filepath.Join(noZstdRoot, "usr/lib/modules", oeKver), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(noZstdRoot, "boot"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(noZstdRoot, "boot", "vmlinuz-"+oeKver), []byte("vmlinuz"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(noZstdRoot, "boot", "config-"+oeKver), []byte("CONFIG_SQUASHFS=m\nCONFIG_SQUASHFS_XZ=y\n# CONFIG_SQUASHFS_ZSTD is not set\n"), 0644); err != nil {
		t.Fatal(err)
	}

	oeInfo, err := DetectKernel(noZstdRoot)
	if err != nil {
		t.Fatalf("DetectKernel(noZstdRoot) failed: %v", err)
	}
	if oeInfo.SquashfsZstd || !oeInfo.SquashfsZstdKnown || oeInfo.RecommendedCompression() != "xz" {
		t.Fatalf("expected SquashfsZstd=false known=true xz, got %+v", oeInfo)
	}
	if got := RecommendedSquashfsCompression(noZstdRoot); got != "xz" {
		t.Fatalf("RecommendedSquashfsCompression(noZstdRoot) = %q, expected xz", got)
	}

	// 3. Gzipped flavor config (/boot/config-lts.gz) where CONFIG_SQUASHFS=m is set without CONFIG_SQUASHFS_ZSTD
	gzRoot := t.TempDir()
	alpKver := "6.12.13-0-lts"
	if err := os.MkdirAll(filepath.Join(gzRoot, "lib/modules", alpKver), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(gzRoot, "boot"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gzRoot, "boot", "vmlinuz-lts"), []byte("vmlinuz"), 0644); err != nil {
		t.Fatal(err)
	}
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write([]byte("CONFIG_SQUASHFS=m\nCONFIG_SQUASHFS_ZLIB=y\nCONFIG_SQUASHFS_XZ=y\n"))
	_ = gw.Close()
	if err := os.WriteFile(filepath.Join(gzRoot, "boot", "config-lts.gz"), gzBuf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	gzInfo, err := DetectKernel(gzRoot)
	if err != nil {
		t.Fatalf("DetectKernel(gzRoot) failed: %v", err)
	}
	if gzInfo.SquashfsZstd || !gzInfo.SquashfsZstdKnown || gzInfo.RecommendedCompression() != "xz" {
		t.Fatalf("expected gzipped config without zstd to fallback to xz, got %+v", gzInfo)
	}

	// 4. Fallback to squashfs.ko ELF inspection when no /boot/config-* exists (Arch-style layout)
	modRoot := t.TempDir()
	archKver := "6.12.4-arch1-1"
	sqModDir := filepath.Join(modRoot, "usr/lib/modules", archKver, "kernel", "fs", "squashfs")
	if err := os.MkdirAll(sqModDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modRoot, "usr/lib/modules", archKver, "vmlinuz"), []byte("vmlinuz"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sqModDir, "squashfs.ko"), []byte("\x7fELF\x00squashfs_xz_uncompress\x00"), 0644); err != nil {
		t.Fatal(err)
	}
	if sup, known := DetectKernelSquashfsZstd(modRoot, archKver); sup || !known {
		t.Fatalf("expected squashfs.ko without zstd symbols to report (false, true), got (%v, %v)", sup, known)
	}
	if err := os.WriteFile(filepath.Join(sqModDir, "squashfs.ko"), []byte("\x7fELF\x00squashfs\x00zstd_init_dstream\x00"), 0644); err != nil {
		t.Fatal(err)
	}
	if sup, known := DetectKernelSquashfsZstd(modRoot, archKver); !sup || !known {
		t.Fatalf("expected squashfs.ko with zstd_init_dstream to report (true, true), got (%v, %v)", sup, known)
	}
}

func TestDetectEmbeddedEFIVendor(t *testing.T) {
	sample := append([]byte("random\x00unicode.pf2\x00fonts\x00/EFI/openkylin\x00sbat,1,"), 0)
	if got := DetectEmbeddedEFIVendor(sample); got != "openkylin" {
		t.Fatalf("DetectEmbeddedEFIVendor = %q, expected %q", got, "openkylin")
	}
	bootOnly := []byte("header\x00/EFI/BOOT\x00/EFI/kylin/grub.cfg\x00")
	if got := DetectEmbeddedEFIVendor(bootOnly); got != "kylin" {
		t.Fatalf("DetectEmbeddedEFIVendor fallback = %q, expected %q", got, "kylin")
	}
}

func TestDetectLiveMediumSequentialMountpoints(t *testing.T) {
	// 1. Empty directories (e.g., /mnt, /cdrom, /run/live/medium on an installed system) must not trigger false positives
	installedRoot := t.TempDir()
	for _, emptyDir := range []string{"mnt", "cdrom", "run/live/medium", "run/initramfs/live", "run/archiso/bootmnt", "run/miso/bootmnt"} {
		if err := os.MkdirAll(filepath.Join(installedRoot, emptyDir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if got := DetectLiveMediumAt(installedRoot); got != "" {
		t.Fatalf("DetectLiveMediumAt on an installed system with empty directories must return \"\", got %q", got)
	}

	// 2. Verify each family's mountpoint with /.disk/info or /live/filesystem.squashfs
	cases := []struct {
		name       string
		mountRel   string
		markerFile string
	}{
		{"live-boot via .disk/info", "run/live/medium", ".disk/info"},
		{"live-boot toram=filesystem.squashfs", "run/live/medium", "filesystem.squashfs"},
		{"live-boot legacy via squashfs", "lib/live/mount/medium", "live/filesystem.squashfs"},
		{"dracut via .disk/info", "run/initramfs/live", ".disk/info"},
		{"dracut via /live/filesystem.squashfs", "run/initramfs/live", "live/filesystem.squashfs"},
		{"archiso via .disk/info", "run/archiso/bootmnt", ".disk/info"},
		{"miso via .disk/info", "run/miso/bootmnt", ".disk/info"},
		{"alpine toram via /lib/live/mount/toram.squashfs", "lib/live/mount", "toram.squashfs"},
		{"dracut rd.live.ram=1 via /run/initramfs/squashed.img", "run/initramfs", "squashed.img"},
		{"archiso copytoram via /run/archiso/copytoram/airootfs.sfs", "run/archiso/copytoram", "airootfs.sfs"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			// Also create an empty /mnt to ensure it does not interfere
			_ = os.MkdirAll(filepath.Join(root, "mnt"), 0755)
			fullMarker := filepath.Join(root, tc.mountRel, tc.markerFile)
			if err := os.MkdirAll(filepath.Dir(fullMarker), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(fullMarker, []byte("live-marker\n"), 0644); err != nil {
				t.Fatal(err)
			}

			want := filepath.Join(root, tc.mountRel)
			if got := DetectLiveMediumAt(root); got != want {
				t.Fatalf("DetectLiveMediumAt = %q, expected %q", got, want)
			}
		})
	}
}

func TestParseRISCVCPUInfoAndDetectRISCVPlatform(t *testing.T) {
	// 1. RVA23U64 + BRS UEFI (ACPI + efivars), e.g. QEMU -cpu rva23s64 or RVA23 hardware
	rva23Root := t.TempDir()
	for _, dir := range []string{"proc", "sys/firmware/efi/efivars", "sys/firmware/acpi/tables"} {
		if err := os.MkdirAll(filepath.Join(rva23Root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	rva23CPUInfo := strings.Join([]string{
		"processor\t: 0",
		"hart\t\t: 0",
		"isa\t\t: rv64imafdcv_zicbom_zicboz_zicntr_zicond_zicsr_zifencei_zihintntl_zihintpause_zihpm_zimop_zfa_zfhmin_zca_zcb_zcd_zcmop_zba_zbb_zbc_zbs_zkt_zvbb_zvfhmin_zvkt_sscofpmf_sstc_svinval_svnapot_svpbmt_zawrs_supm",
		"mmu\t\t: sv48",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(rva23Root, "proc/cpuinfo"), []byte(rva23CPUInfo), 0644); err != nil {
		t.Fatal(err)
	}

	got23 := DetectRISCVPlatform(rva23Root)
	if got23.ISAProfile != RISCVProfileRVA23U64 || !got23.RVA23Ready || len(got23.MissingRVA23) != 0 {
		t.Fatalf("expected RVA23U64 ready with no missing extensions, got %+v", got23)
	}
	if !got23.UEFI || !got23.EFIVars || !got23.BRSReady || got23.HWDesc != "acpi" || got23.MMU != "sv48" {
		t.Fatalf("unexpected RVA23 BRS/UEFI info: %+v", got23)
	}
	if !strings.Contains(got23.ISASummary(), "RVA23U64") || !strings.Contains(got23.FirmwareSummary(), "ACPI") {
		t.Fatalf("unexpected summaries: isa=%q fw=%q", got23.ISASummary(), got23.FirmwareSummary())
	}

	// 2. SpacemiT K1 / X60 (RVA22U64 + Vector, non-UEFI DeviceTree boot)
	k1Root := t.TempDir()
	for _, dir := range []string{"proc", "sys/firmware/devicetree/base"} {
		if err := os.MkdirAll(filepath.Join(k1Root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	k1CPUInfo := strings.Join([]string{
		"processor\t: 0",
		"hart\t\t: 0",
		"isa\t\t: rv64imafdcv_zicbom_zicboz_zicntr_zicsr_zifencei_zihintpause_zihpm_zfh_zca_zcd_zba_zbb_zbc_zbs_zkt_zvbb_zvfh_zvkt_sscofpmf_sstc_svinval_svnapot_svpbmt",
		"mmu\t\t: sv39",
		"uarch\t\t: spacemit,x60",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(k1Root, "proc/cpuinfo"), []byte(k1CPUInfo), 0644); err != nil {
		t.Fatal(err)
	}

	gotK1 := DetectRISCVPlatform(k1Root)
	if gotK1.ISAProfile != RISCVProfileRVA22U64 || gotK1.RVA23Ready {
		t.Fatalf("expected SpacemiT K1 classified as RVA22U64 (RVA23Ready=false), got %+v", gotK1)
	}
	wantMissingK1 := []string{"zawrs", "zcb", "zcmop", "zfa", "zicond", "zihintntl", "zimop"}
	if !reflect.DeepEqual(gotK1.MissingRVA23, wantMissingK1) {
		t.Fatalf("K1 MissingRVA23 = %v, want %v", gotK1.MissingRVA23, wantMissingK1)
	}
	if gotK1.UEFI || gotK1.BRSReady || gotK1.HWDesc != "devicetree" || gotK1.Uarch != "spacemit,x60" {
		t.Fatalf("unexpected K1 platform metadata: %+v", gotK1)
	}

	// 3. StarFive JH7110 / SiFive U74 (RVA20U64) + versioned ISA token handling
	u74 := ParseRISCVCPUInfo("processor : 0\nisa : rv64i2p1m2p0a2p1f2p2d2p2c2p0_zicsr2p0_zifencei2p0_zba1p0_zbb1p0\nmmu : sv39\n")
	if u74.ISAProfile != RISCVProfileRVA20U64 || u74.RVA23Ready {
		t.Fatalf("expected SiFive U74 classified as RVA20U64, got %+v", u74)
	}

	// 4. Heterogeneous multi-hart intersection must report only extensions common to all harts
	hetero := ParseRISCVCPUInfo(strings.Join([]string{
		"processor : 0",
		"hart isa : rv64gc_v_zba_zbb_zbs_zicbom_zicboz_zihintpause_zihintntl_zfhmin_zfa_zcb_zicond_zimop_zcmop_zawrs_zvfhmin_zvbb_zvkt",
		"processor : 1",
		"hart isa : rv64gc_v_zba_zbb_zbs_zicbom_zicboz_zihintpause_zfhmin",
	}, "\n"))
	if hetero.ISAProfile != RISCVProfileRVA22U64 || hetero.RVA23Ready {
		t.Fatalf("expected heterogeneous cluster intersection to fall back to RVA22U64, got %+v", hetero)
	}
}

func TestNormalizeArchAndLinuxUnameArchLoong64(t *testing.T) {
	for _, in := range []string{"loong64", "loongarch64", "LOONGARCH64", " loong64 "} {
		if got := NormalizeArch(in); got != "loong64" {
			t.Errorf("NormalizeArch(%q) = %q, want loong64", in, got)
		}
		if !IsLoong64(in) {
			t.Errorf("IsLoong64(%q) = false, want true", in)
		}
	}
	if IsLoong64("riscv64") || IsLoong64("arm64") || IsLoong64("amd64") {
		t.Errorf("IsLoong64 returned true for non-LoongArch architecture")
	}
	if got := LinuxUnameArch("loong64"); got != "loongarch64" {
		t.Errorf("LinuxUnameArch(loong64) = %q, want loongarch64", got)
	}
	if got := LinuxUnameArch("loongarch64"); got != "loongarch64" {
		t.Errorf("LinuxUnameArch(loongarch64) = %q, want loongarch64", got)
	}
	if got := LinuxUnameArch("arm64"); got != "aarch64" {
		t.Errorf("LinuxUnameArch(arm64) = %q, want aarch64", got)
	}
	if got := LinuxUnameArch("amd64"); got != "x86_64" {
		t.Errorf("LinuxUnameArch(amd64) = %q, want x86_64", got)
	}
}
