package system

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

	if err := copyTreePreserving(src, dst); err != nil {
		t.Fatalf("copyTreePreserving fallita: %v", err)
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

func TestSquashfsCompressionArgs(t *testing.T) {
	zstd := SquashfsCompressionArgs("", 0, "amd64")
	if !reflect.DeepEqual(zstd, []string{"-comp", "zstd", "-Xcompression-level", "3"}) {
		t.Errorf("default zstd inatteso: %v", zstd)
	}

	xzX86 := SquashfsCompressionArgs("xz", 0, "amd64")
	if !reflect.DeepEqual(xzX86, []string{"-comp", "xz", "-Xbcj", "x86", "-Xdict-size", "1M"}) {
		t.Errorf("xz amd64 inatteso: %v", xzX86)
	}

	xzArm := SquashfsCompressionArgs("xz", 0, "arm64")
	if !reflect.DeepEqual(xzArm, []string{"-comp", "xz", "-Xdict-size", "1M"}) {
		t.Errorf("xz arm64 non deve usare filtro x86: %v", xzArm)
	}
}

func TestBuildXorrisoArgs(t *testing.T) {
	opts := XorrisoOptions{
		SourceDir:   "/home/eggs/isodir",
		OutputFile:  "/home/eggs/eggs.iso",
		VolumeLabel: "EGGS_LIVE",
		IsolinuxBin: "isolinux/isolinux.bin",
		IsolinuxCat: "isolinux/boot.cat",
		Isohdpfx:    "/usr/lib/ISOLINUX/isohdpfx.bin",
		EfiImg:      "boot/grub/efi.img",
	}

	hybrid, err := BuildXorrisoArgs(opts, true, true)
	if err != nil {
		t.Fatalf("BuildXorrisoArgs hybrid fallita: %v", err)
	}
	joinedHybrid := strings.Join(hybrid, " ")
	for _, token := range []string{"-eltorito-boot isolinux/isolinux.bin", "-isohybrid-mbr /usr/lib/ISOLINUX/isohdpfx.bin", "-eltorito-alt-boot -e boot/grub/efi.img", "-isohybrid-gpt-basdat"} {
		if !strings.Contains(joinedHybrid, token) {
			t.Errorf("argomenti hybrid privi di %q: %s", token, joinedHybrid)
		}
	}

	uefiOnly, err := BuildXorrisoArgs(opts, false, true)
	if err != nil {
		t.Fatalf("BuildXorrisoArgs pure-UEFI fallita: %v", err)
	}
	joinedUEFI := strings.Join(uefiOnly, " ")
	if strings.Contains(joinedUEFI, "-eltorito-alt-boot") || strings.Contains(joinedUEFI, "isolinux") {
		t.Errorf("pure-UEFI non deve includere isolinux o alt-boot: %s", joinedUEFI)
	}
	if !strings.Contains(joinedUEFI, "-e boot/grub/efi.img -no-emul-boot -isohybrid-gpt-basdat") {
		t.Errorf("argomenti pure-UEFI incompleti: %s", joinedUEFI)
	}
}
