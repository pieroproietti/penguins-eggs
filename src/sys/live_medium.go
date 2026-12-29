package sys

import (
	"os"
	"path/filepath"
	"strings"
)

// LiveMediumMountPoints lists in priority order the actual live medium mountpoints
// used across initramfs families (live-boot, dracut, archiso, miso, casper, alpine).
var LiveMediumMountPoints = []string{
	"/run/live/medium",       // Debian, Devuan, openKylin, Ubuntu/Mint (live-boot / casper)
	"/lib/live/mount/medium", // live-boot legacy
	"/lib/live/mount",        // Alpine live RAM mode (/lib/live/mount/toram.squashfs)
	"/run/initramfs/live",    // Fedora, openSUSE, Garuda, EndeavourOS (dracut dmsquash-live)
	"/run/initramfs",         // dracut rd.live.ram=1 (/run/initramfs/squashed.img)
	"/run/archiso/bootmnt",   // Arch Linux and derivatives (archiso)
	"/run/archiso/copytoram", // Arch Linux copytoram
	"/run/miso/bootmnt",      // Manjaro / BigLinux (miso)
	"/run/miso/copytoram",    // Manjaro copytoram
	"/cdrom",                 // Ubuntu / Mint (casper)
	"/mnt",                   // Alpine live
}

var liveMediumSquashCandidates = []string{
	"live/filesystem.squashfs",
	"filesystem.squashfs",
	"toram.squashfs",
	"squashed.img",
	"casper/filesystem.squashfs",
	"live/x86_64/airootfs.sfs",
	"live/aarch64/airootfs.sfs",
	"live/riscv64/airootfs.sfs",
	"live/loongarch64/airootfs.sfs",
	"live/airootfs.sfs",
	"airootfs.sfs",
	"live/x86_64/livefs.sfs",
	"live/x86_64/rootfs.sfs",
	"live/aarch64/livefs.sfs",
	"live/aarch64/rootfs.sfs",
	"live/riscv64/livefs.sfs",
	"live/riscv64/rootfs.sfs",
	"live/loongarch64/livefs.sfs",
	"live/loongarch64/rootfs.sfs",
	"live/livefs.sfs",
	"live/rootfs.sfs",
	"livefs.sfs",
	"rootfs.sfs",
	// Compatibility with upstream/legacy layouts
	"LiveOS/squashfs.img",
	"arch/x86_64/airootfs.sfs",
	"arch/aarch64/airootfs.sfs",
	"arch/riscv64/airootfs.sfs",
	"arch/loongarch64/airootfs.sfs",
	"arch/airootfs.sfs",
	"manjaro/x86_64/livefs.sfs",
	"manjaro/x86_64/rootfs.sfs",
	"manjaro/aarch64/livefs.sfs",
	"manjaro/aarch64/rootfs.sfs",
	"manjaro/rootfs.sfs",
}

// HasLiveMediumMarker checks whether mediumDir is an actually mounted live medium
// by verifying the presence of /.disk/info, /.disk/id/<uuid>, or /live/filesystem.squashfs
// (or the SquashFS image of the corresponding family).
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

// FindLiveSquashfsInMedium returns the SquashFS image path inside
// a live mountpoint, or "" if absent.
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

// DetectLiveMedium dynamically detects at runtime the live ISO/USB medium mountpoint on "/".
func DetectLiveMedium() string {
	return DetectLiveMediumAt("/")
}

// DetectLiveMediumAt sequentially probes actual live medium mountpoints across families under rootDir
// (/run/live/medium, /lib/live/mount/medium, /run/initramfs/live, /run/archiso/bootmnt, /run/miso/bootmnt, ...)
// returning the first one exposing /.disk/info or /live/filesystem.squashfs (or equivalent markers).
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
