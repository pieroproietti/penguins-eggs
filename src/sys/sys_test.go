package sys

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestValidateWorkDir(t *testing.T) {
	invalid := []string{"", "   ", "/", "///", ".", "relative/path", "../eggs"}
	for _, p := range invalid {
		if _, err := ValidateWorkDir(p); err == nil {
			t.Errorf("ValidateWorkDir(%q) doveva fallire ma ha restituito nil", p)
		}
	}

	got, err := ValidateWorkDir("/home/eggs/build/../")
	if err != nil {
		t.Fatalf("ValidateWorkDir valida fallita: %v", err)
	}
	if got != "/home/eggs" {
		t.Errorf("got %q, atteso %q", got, "/home/eggs")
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
		"tmpfs /home/eggs/dir\\040con\\040spazi tmpfs rw 0 0",
	}, "\n")

	mounts, err := parseWorkDirMounts(strings.NewReader(procMountsSample), "/home/eggs")
	if err != nil {
		t.Fatalf("parseWorkDirMounts fallita: %v", err)
	}

	// Verifica esclusione di "/", "/home" e del falso prefisso "/home/eggs-backup/tmp"
	for _, m := range mounts {
		if strings.HasPrefix(m, "/home/eggs-backup") || m == "/" || m == "/home" {
			t.Fatalf("mount estraneo incluso per errore: %s", m)
		}
	}

	expected := []string{
		"/home/eggs/.overlay/lowerdir/usr", // len 32
		"/home/eggs/dir con spazi",         // len 24 (decodificato da \040)
		"/home/eggs/liveroot/proc",         // len 24
		"/home/eggs/liveroot/usr",          // len 23
		"/home/eggs/liveroot",              // len 19 (self-bind #2)
		"/home/eggs/liveroot",              // len 19 (self-bind #1)
	}

	if !reflect.DeepEqual(mounts, expected) {
		t.Errorf("ordine mount errato:\ngot:  %#v\nwant: %#v", mounts, expected)
	}
}

func TestEternitGuardCloseIdempotent(t *testing.T) {
	tmp := t.TempDir()
	guard, err := StartEternitGuard(tmp)
	if err != nil {
		t.Fatalf("StartEternitGuard fallita: %v", err)
	}
	if err := guard.Close(); err != nil {
		t.Fatalf("primo Close() fallito: %v", err)
	}
	if err := guard.Close(); err != nil {
		t.Fatalf("secondo Close() (idempotenza) fallito: %v", err)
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
	// Symlink relativo anche verso destinazione non esistente (tipico di /etc)
	if err := os.Symlink("../usr/share/zoneinfo/UTC", filepath.Join(src, "localtime")); err != nil {
		t.Fatal(err)
	}

	if err := CopyTreePreserving(src, dst); err != nil {
		t.Fatalf("CopyTreePreserving fallita: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dst, "conf", "hostname"))
	if err != nil || string(data) != "eggs\n" {
		t.Fatalf("contenuto file copiato non valido: %q (%v)", string(data), err)
	}

	linkTarget, err := os.Readlink(filepath.Join(dst, "localtime"))
	if err != nil {
		t.Fatalf("symlink non preservato: %v", err)
	}
	if linkTarget != "../usr/share/zoneinfo/UTC" {
		t.Errorf("target symlink = %q, atteso %q", linkTarget, "../usr/share/zoneinfo/UTC")
	}
}

func TestCryptSHA512GlibcVector(t *testing.T) {
	// Vettore ufficiale della specifica Ulrich Drepper (glibc crypt SHA-512, 5000 round)
	got := CryptSHA512("Hello world!", "saltstring")
	want := "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"
	if got != want {
		t.Fatalf("CryptSHA512 non conforme a glibc:\ngot:  %s\nwant: %s", got, want)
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
		t.Fatalf("DetectKernel fallita: %v", err)
	}
	if info.Version != kver || info.VmlinuzPath != vmlinuz {
		t.Errorf("DetectKernel = %+v, atteso version=%s path=%s", info, kver, vmlinuz)
	}

	// Alpine Linux: /lib/modules/6.12.13-0-lts deve risolvere /boot/vmlinuz-lts anche se è presente vmlinuz-virt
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
		t.Fatalf("DetectKernel(alpine) fallita: %v", err)
	}
	if alpInfo.Version != alpKver || alpInfo.VmlinuzPath != vmlinuzLts {
		t.Errorf("DetectKernel(alpine) = %+v, atteso version=%s path=%s", alpInfo, alpKver, vmlinuzLts)
	}
}

func TestDetectEmbeddedEFIVendor(t *testing.T) {
	sample := append([]byte("random\x00unicode.pf2\x00fonts\x00/EFI/openkylin\x00sbat,1,"), 0)
	if got := DetectEmbeddedEFIVendor(sample); got != "openkylin" {
		t.Fatalf("DetectEmbeddedEFIVendor = %q, atteso %q", got, "openkylin")
	}
	bootOnly := []byte("header\x00/EFI/BOOT\x00/EFI/kylin/grub.cfg\x00")
	if got := DetectEmbeddedEFIVendor(bootOnly); got != "kylin" {
		t.Fatalf("DetectEmbeddedEFIVendor fallback = %q, atteso %q", got, "kylin")
	}
}

func TestDetectLiveMediumSequentialMountpoints(t *testing.T) {
	// 1. Directory vuote (es. /mnt, /cdrom, /run/live/medium su sistema installato) non devono dare falsi positivi
	installedRoot := t.TempDir()
	for _, emptyDir := range []string{"mnt", "cdrom", "run/live/medium", "run/initramfs/live", "run/archiso/bootmnt", "run/miso/bootmnt"} {
		if err := os.MkdirAll(filepath.Join(installedRoot, emptyDir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if got := DetectLiveMediumAt(installedRoot); got != "" {
		t.Fatalf("DetectLiveMediumAt su sistema installato con directory vuote deve restituire \"\", ottenuto %q", got)
	}

	// 2. Verifica ciascun mountpoint delle varie famiglie con /.disk/info oppure /live/filesystem.squashfs
	cases := []struct {
		name       string
		mountRel   string
		markerFile string
	}{
		{"live-boot via .disk/info", "run/live/medium", ".disk/info"},
		{"live-boot legacy via squashfs", "lib/live/mount/medium", "live/filesystem.squashfs"},
		{"dracut via .disk/info", "run/initramfs/live", ".disk/info"},
		{"dracut via /live/filesystem.squashfs", "run/initramfs/live", "live/filesystem.squashfs"},
		{"archiso via .disk/info", "run/archiso/bootmnt", ".disk/info"},
		{"miso via .disk/info", "run/miso/bootmnt", ".disk/info"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			// Crea anche /mnt vuoto per verificare che non interferisca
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
				t.Fatalf("DetectLiveMediumAt = %q, atteso %q", got, want)
			}
		})
	}
}
