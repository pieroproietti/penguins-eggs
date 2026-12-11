package sys

import (
	"os"
	"path/filepath"
	"strings"
)

// LiveMediumMountPoints elenca in ordine di priorità i mountpoint reali del supporto live
// utilizzati dalle diverse famiglie di initramfs (live-boot, dracut, archiso, miso, casper, alpine).
var LiveMediumMountPoints = []string{
	"/run/live/medium",       // Debian, Devuan, openKylin, Ubuntu/Mint (live-boot / casper)
	"/lib/live/mount/medium", // live-boot legacy
	"/run/initramfs/live",    // Fedora, openSUSE, Garuda, EndeavourOS (dracut dmsquash-live)
	"/run/archiso/bootmnt",   // Arch Linux e derivate (archiso)
	"/run/miso/bootmnt",      // Manjaro / BigLinux (miso)
	"/cdrom",                 // Ubuntu / Mint (casper)
	"/mnt",                   // Alpine live
}

var liveMediumSquashCandidates = []string{
	"live/filesystem.squashfs",
	"casper/filesystem.squashfs",
	"live/x86_64/airootfs.sfs",
	"live/aarch64/airootfs.sfs",
	"live/riscv64/airootfs.sfs",
	"live/airootfs.sfs",
	"live/x86_64/livefs.sfs",
	"live/x86_64/rootfs.sfs",
	"live/aarch64/livefs.sfs",
	"live/aarch64/rootfs.sfs",
	"live/riscv64/livefs.sfs",
	"live/riscv64/rootfs.sfs",
	"live/livefs.sfs",
	"live/rootfs.sfs",
	// Compatibilità con layout upstream/legacy
	"LiveOS/squashfs.img",
	"arch/x86_64/airootfs.sfs",
	"arch/aarch64/airootfs.sfs",
	"arch/riscv64/airootfs.sfs",
	"arch/airootfs.sfs",
	"manjaro/x86_64/livefs.sfs",
	"manjaro/x86_64/rootfs.sfs",
	"manjaro/aarch64/livefs.sfs",
	"manjaro/aarch64/rootfs.sfs",
	"manjaro/rootfs.sfs",
}

// HasLiveMediumMarker verifica che mediumDir sia un supporto live effettivamente montato
// controllando la presenza di /.disk/info, /.disk/id/<uuid> o /live/filesystem.squashfs
// (o dell'immagine SquashFS della rispettiva famiglia).
func HasLiveMediumMarker(mediumDir string) bool {
	st, err := os.Stat(mediumDir)
	if err != nil || !st.IsDir() {
		return false
	}
	if RegularFileExists(filepath.Join(mediumDir, ".disk", "info")) {
		return true
	}
	if RegularFileExists(filepath.Join(mediumDir, "live", "filesystem.squashfs")) {
		return true
	}
	if entries, err := os.ReadDir(filepath.Join(mediumDir, ".disk", "id")); err == nil {
		for _, e := range entries {
			if !e.IsDir() && e.Name() != "" {
				return true
			}
		}
	}
	return FindLiveSquashfsInMedium(mediumDir) != ""
}

// FindLiveSquashfsInMedium restituisce il percorso dell'immagine SquashFS all'interno
// di un mountpoint live, oppure "" se assente.
func FindLiveSquashfsInMedium(mediumDir string) string {
	if mediumDir == "" {
		return ""
	}
	for _, rel := range liveMediumSquashCandidates {
		cand := filepath.Join(mediumDir, rel)
		if RegularFileExists(cand) {
			return cand
		}
	}
	return ""
}

// DetectLiveMedium rileva dinamicamente a runtime il mountpoint del supporto ISO/USB live su "/".
func DetectLiveMedium() string {
	return DetectLiveMediumAt("/")
}

// DetectLiveMediumAt verifica in sequenza i mountpoint reali delle varie famiglie sotto rootDir
// (/run/live/medium, /lib/live/mount/medium, /run/initramfs/live, /run/archiso/bootmnt, /run/miso/bootmnt, ...)
// restituendo il primo che espone /.disk/info o /live/filesystem.squashfs (o i marcatori equivalenti).
func DetectLiveMediumAt(rootDir string) string {
	if rootDir == "" {
		rootDir = "/"
	}
	for _, mp := range LiveMediumMountPoints {
		cand := joinRootMountPoint(rootDir, mp)
		if HasLiveMediumMarker(cand) {
			return cand
		}
	}
	return ""
}

func joinRootMountPoint(rootDir, mp string) string {
	cleanRoot := filepath.Clean(rootDir)
	if cleanRoot == "/" {
		return mp
	}
	return filepath.Join(cleanRoot, strings.TrimPrefix(mp, "/"))
}
