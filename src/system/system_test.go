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

func TestCryptSHA512GlibcVector(t *testing.T) {
	// Vettore ufficiale della specifica Ulrich Drepper (glibc crypt SHA-512, 5000 round)
	got := CryptSHA512("Hello world!", "saltstring")
	want := "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"
	if got != want {
		t.Fatalf("CryptSHA512 non conforme a glibc:\ngot:  %s\nwant: %s", got, want)
	}
}

func TestSanitizeAndConfigureLiveUser(t *testing.T) {
	root := t.TempDir()
	etc := filepath.Join(root, "etc")
	if err := os.MkdirAll(filepath.Join(etc, "skel"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "usr/bin"), 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root, "usr/bin/bash"), []byte("#!/bin/sh\n"), 0755)
	_ = os.WriteFile(filepath.Join(etc, "skel/.bashrc"), []byte("# skel\n"), 0644)

	_ = os.WriteFile(filepath.Join(etc, "passwd"), []byte(strings.Join([]string{
		"root:x:0:0:root:/root:/bin/bash",
		"daemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin",
		"artisan:x:1000:1000:Artisan:/home/artisan:/bin/bash",
		"nobody:x:65534:65534:nobody:/nonexistent:/usr/sbin/nologin",
	}, "\n")+"\n"), 0644)

	_ = os.WriteFile(filepath.Join(etc, "shadow"), []byte(strings.Join([]string{
		"root:$6$hostsalt$oldsecretrootpasswordhash:19700:0:99999:7:::",
		"daemon:*:19700:0:99999:7:::",
		"artisan:$6$hostsalt$artisansecrethash:19700:0:99999:7:::",
		"nobody:*:19700:0:99999:7:::",
	}, "\n")+"\n"), 0640)

	_ = os.WriteFile(filepath.Join(etc, "group"), []byte(strings.Join([]string{
		"root:x:0:",
		"sudo:x:27:",
		"video:x:44:",
		"artisan:x:1000:",
		"nogroup:x:65534:",
	}, "\n")+"\n"), 0644)

	if err := SanitizeLiveSystem(root, "debian-live"); err != nil {
		t.Fatalf("SanitizeLiveSystem fallita: %v", err)
	}
	if err := ConfigureStandardLiveUser(root, LiveUserOptions{Username: "live", Password: "evolution"}); err != nil {
		t.Fatalf("ConfigureStandardLiveUser fallita: %v", err)
	}

	passwdRaw, _ := os.ReadFile(filepath.Join(etc, "passwd"))
	if strings.Contains(string(passwdRaw), "artisan:") {
		t.Errorf("utente host artisan non rimosso da passwd:\n%s", string(passwdRaw))
	}
	if !strings.Contains(string(passwdRaw), "live:x:1000:1000:") || !strings.Contains(string(passwdRaw), "nobody:x:65534:") {
		t.Errorf("passwd non contiene live o ha rimosso nobody:\n%s", string(passwdRaw))
	}

	shadowRaw, _ := os.ReadFile(filepath.Join(etc, "shadow"))
	if strings.Contains(string(shadowRaw), "artisan:") || strings.Contains(string(shadowRaw), "oldsecretrootpasswordhash") {
		t.Errorf("shadow contiene ancora segreti dell'host:\n%s", string(shadowRaw))
	}

	groupRaw, _ := os.ReadFile(filepath.Join(etc, "group"))
	if !strings.Contains(string(groupRaw), "sudo:x:27:live") {
		t.Errorf("utente live non aggiunto al gruppo sudo:\n%s", string(groupRaw))
	}

	if !regularFileExists(filepath.Join(root, "home/live/.bashrc")) {
		t.Errorf("file /etc/skel/.bashrc non copiato in /home/live")
	}
	if !regularFileExists(filepath.Join(etc, "sudoers.d/99-live")) {
		t.Errorf("file sudoers.d/99-live mancante")
	}
	if !regularFileExists(filepath.Join(etc, "systemd/system/getty@tty1.service.d/autologin.conf")) {
		t.Errorf("drop-in systemd autologin TTY1 mancante")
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
}

func TestWriteBootMenus(t *testing.T) {
	isoDir := t.TempDir()
	for _, d := range []string{"boot/grub", "isolinux", "EFI/BOOT"} {
		if err := os.MkdirAll(filepath.Join(isoDir, d), 0755); err != nil {
			t.Fatal(err)
		}
	}

	err := writeBootMenus(BootMenuParams{
		IsoDir:        isoDir,
		VolumeLabel:   "EGGS_LIVE",
		LiveDir:       "live",
		InitramfsName: "initrd.img",
		KernelArgs:    "boot=live components cow_spacesize=2G quiet splash",
		EnableRamMode: true,
	}, "Debian GNU/Linux 13 (trixie)")
	if err != nil {
		t.Fatalf("writeBootMenus fallita: %v", err)
	}

	grubCfg, _ := os.ReadFile(filepath.Join(isoDir, "boot/grub/grub.cfg"))
	if !strings.Contains(string(grubCfg), "linux /live/vmlinuz boot=live") || !strings.Contains(string(grubCfg), "--label EGGS_LIVE") {
		t.Errorf("grub.cfg incompleto:\n%s", string(grubCfg))
	}
	trampoline, _ := os.ReadFile(filepath.Join(isoDir, "EFI/BOOT/grub.cfg"))
	if !strings.Contains(string(trampoline), "configfile ($root)/boot/grub/grub.cfg") ||
		strings.Contains(string(trampoline), "set prefix=($root)/boot/grub") ||
		!strings.Contains(string(trampoline), "--file /live/vmlinuz") {
		t.Errorf("trampolino EFI errato (non deve sovrascrivere $prefix di memdisk e deve avere fallback --file):\n%s", string(trampoline))
	}
}

func TestDetectEmbeddedEFIVendorAndOpenKylinExcludes(t *testing.T) {
	sample := append([]byte("random\x00unicode.pf2\x00fonts\x00/EFI/openkylin\x00sbat,1,"), 0)
	if got := DetectEmbeddedEFIVendor(sample); got != "openkylin" {
		t.Fatalf("DetectEmbeddedEFIVendor = %q, atteso %q", got, "openkylin")
	}
	bootOnly := []byte("header\x00/EFI/BOOT\x00/EFI/kylin/grub.cfg\x00")
	if got := DetectEmbeddedEFIVendor(bootOnly); got != "kylin" {
		t.Fatalf("DetectEmbeddedEFIVendor fallback = %q, atteso %q", got, "kylin")
	}

	work := filepath.Join(t.TempDir(), "eggs")
	if err := os.MkdirAll(work, 0755); err != nil {
		t.Fatal(err)
	}
	exclFile, err := WriteSquashfsExcludeFile(work, ModeStandard)
	if err != nil {
		t.Fatalf("WriteSquashfsExcludeFile: %v", err)
	}
	raw, _ := os.ReadFile(exclFile)
	for _, entry := range []string{"etc/grub.d/42_openkylin_multiboot", "etc/openkylin-installer", "etc/rc*.d/*cryptdisks*"} {
		if !strings.Contains(string(raw), entry) {
			t.Errorf("excludes.list privo di %q", entry)
		}
	}
}

func TestLuksCryptoConfigAndContainerSize(t *testing.T) {
	def := DefaultLuksCryptoConfig()
	args := strings.Join(def.FormatCryptsetupArgs(), " ")
	for _, expected := range []string{
		"--type luks2",
		"--cipher aes-xts-plain64",
		"--key-size 512",
		"--hash sha256",
		"--sector-size 512",
		"--pbkdf argon2id",
		"--pbkdf-memory 524288",
		"--pbkdf-parallel 4",
	} {
		if !strings.Contains(args, expected) {
			t.Errorf("FormatCryptsetupArgs default manca di %q: %s", expected, args)
		}
	}

	pbkdf2Cfg := LuksCryptoConfig{Pbkdf: "pbkdf2", IterTime: 5000}
	pbkdf2Args := strings.Join(pbkdf2Cfg.FormatCryptsetupArgs(), " ")
	if !strings.Contains(pbkdf2Args, "--pbkdf pbkdf2 --iter-time 5000") || strings.Contains(pbkdf2Args, "--pbkdf-memory") {
		t.Errorf("FormatCryptsetupArgs pbkdf2 errato: %s", pbkdf2Args)
	}

	const sqfs = int64(800 * 1024 * 1024)
	sz := ComputeLuksContainerSize(sqfs)
	if sz <= sqfs || sz%(4*1024*1024) != 0 {
		t.Errorf("ComputeLuksContainerSize(%d) = %d (non allineato a 4 MiB o insufficiente)", sqfs, sz)
	}
}
