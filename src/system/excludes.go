package system

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// WriteSquashfsExcludeFile genera il file di esclusioni (-ef) per mksquashfs dentro workDir,
// escludendo pseudo-filesystem, identità univoche dell'host, cache pacchetti/container
// e l'area di lavoro stessa per impedire ricorsioni infinite.
func WriteSquashfsExcludeFile(workDir string, mode RemasterMode) (string, error) {
	cleanWork, err := ValidateWorkDir(workDir)
	if err != nil {
		return "", err
	}

	relWork := strings.TrimPrefix(cleanWork, "/")

	excludes := []string{
		// 1. Filesystem virtuali e directory temporanee
		"dev/*",
		"proc/*",
		"sys/*",
		"run/*",
		"tmp/*",
		"var/tmp/*",
		"var/tmp/.??*",
		"mnt",
		"media",
		"lost+found",

		// 2. Autoesclusione dell'area di build (evita ricorsione su squashfs/ISO/overlay)
		relWork,
		filepath.Join(relWork, "*"),
		filepath.Join(relWork, ".overlay") + "/*",
		filepath.Join(relWork, "isodir") + "/*",
		filepath.Join(relWork, "liveroot"),

		// 3. Stato hardware, rete e identità macchina (rigenerati al boot live)
		"boot/efi/EFI",
		"boot/eggs-initrd.img",
		"boot/initramfs-0-rescue-*.img",
		"boot/vmlinuz-0-rescue-*",
		"etc/mtab",
		"etc/machine-id",
		"var/lib/dbus/machine-id",
		"var/lib/systemd/random-seed",
		"etc/resolv.conf",
		"etc/adjtime",
		"etc/udev/rules.d/70-persistent-cd.rules",
		"etc/udev/rules.d/70-persistent-net.rules",
		"etc/NetworkManager/system-connections/*",
		"var/lib/NetworkManager/secret_key",
		"etc/ssh/ssh_host_*",
		"etc/rc*.d/*cryptdisks*",
		"etc/grub.d/42_openkylin_multiboot",
		"etc/openkylin-installer",
		"etc/openkylin-installer/*",
		"swapfile",

		// 4. Cache gestori pacchetti e log volatili
		"var/cache/apt/archives/*",
		"var/cache/apt/*.bin",
		"var/lib/apt/lists/*",
		"var/cache/pacman/pkg/*",
		"var/lib/pacman/sync/*",
		"var/cache/dnf/*",
		"var/cache/libdnf5/*",
		"var/cache/zypp/*",
		"var/cache/PackageKit/*",
		"var/cache/penguins-eggs/*",
		"var/log/journal/*",
		"var/lib/dhcp/*",
		"var/mail/*",
		"var/spool/mail/*",

		// 5. Storage container / VM pesanti sull'host
		"var/lib/docker/*",
		"var/lib/containerd/*",
		"var/lib/containers/*",
		"var/lib/lxc/*",
		"var/lib/lxd/*",
		"var/lib/machines/*",
		"var/lib/libvirt/images/*",
		"var/lib/snapd/*",
		"var/snap/*",
		"snap/*",
	}

	// File di swap aggiuntivi eventualmente dichiarati nell'/etc/fstab dell'host
	excludes = append(excludes, detectHostSwapFiles("/etc/fstab")...)

	// Pattern personalizzati definiti dall'utente in /etc/penguins-eggs.d/custom.exclude.list
	excludes = append(excludes, readCustomExcludeFile("/etc/penguins-eggs.d/custom.exclude.list")...)

	if mode != ModeClone && mode != ModeCrypted {
		excludes = append(excludes,
			"root/*",
			"root/.??*",
		)
	} else {
		excludes = append(excludes,
			"root/.bash_history",
			"root/.zsh_history",
			"root/.cache",
		)
	}

	outPath := filepath.Join(cleanWork, "excludes.list")
	content := strings.Join(excludes, "\n") + "\n"
	if err := os.WriteFile(outPath, []byte(content), 0644); err != nil {
		return "", err
	}
	return outPath, nil
}

func detectHostSwapFiles(fstabPath string) []string {
	f, err := os.Open(fstabPath)
	if err != nil {
		return nil
	}
	defer f.Close()

	var swaps []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[2] == "swap" && strings.HasPrefix(fields[0], "/") && !strings.HasPrefix(fields[0], "/dev/") {
			swaps = append(swaps, strings.TrimPrefix(fields[0], "/"))
		}
	}
	return swaps
}

func readCustomExcludeFile(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var custom []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		custom = append(custom, strings.TrimPrefix(line, "/"))
	}
	return custom
}
