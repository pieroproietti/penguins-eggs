package tools

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"penguins-eggs/src/sys"
)

// GenerateGrub40 inspects any Linux ISO (via bsdtar or xorriso),
// extracts kernel, initrd, and loopback boot parameters (including Btrfs subvolume resolution),
// and prints or injects the menu entry block into /etc/grub.d/40_custom.
func GenerateGrub40(isoPath string, appVersion string, write bool, out io.Writer) error {
	absPath, err := filepath.Abs(isoPath)
	if err != nil {
		return fmt.Errorf("invalid ISO path: %w", err)
	}
	info, err := os.Stat(absPath)
	if err != nil {
		return fmt.Errorf("cannot access %s: %w", absPath, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a directory, expected an .iso file", absPath)
	}

	var sizeStr string
	if info.Size() >= 1024*1024*1024 {
		sizeStr = fmt.Sprintf("%.2f GiB", float64(info.Size())/(1024*1024*1024))
	} else {
		sizeStr = fmt.Sprintf("%.2f MiB", float64(info.Size())/(1024*1024))
	}

	isoName := filepath.Base(absPath)
	mountsRaw, _ := os.ReadFile("/proc/mounts")
	grubPath := calculateGrubPathFromMounts(absPath, string(mountsRaw))

	if _, err1 := os.Stat("/boot/grub"); os.IsNotExist(err1) {
		if _, err2 := os.Stat("/boot/grub2"); os.IsNotExist(err2) {
			fmt.Fprintln(out, "Warning: /boot/grub and /boot/grub2 were not found on this host (the generated entry works on GRUB-managed machines).")
		}
	}

	updateCmd := detectGrubUpdateCommand("/")
	kernelPath, initrdPath, kernelParams, useLoopbackCfg := inspectISOForLoopback(absPath)

	startMarker := fmt.Sprintf("# >>> penguins-eggs start: %s <<<", isoName)
	endMarker := fmt.Sprintf("# >>> penguins-eggs end: %s <<<", isoName)

	var grubEntry string
	if useLoopbackCfg {
		grubEntry = fmt.Sprintf(`%s
menuentry "penguins-eggs: %s (via loopback.cfg)" --class isoboot {
    insmod part_gpt
    insmod part_msdos
    insmod ext2
    insmod btrfs
    insmod iso9660
    insmod loopback

    set isofile="%s"
    search --no-floppy --set=root --file $isofile
    loopback loop $isofile

    set iso_path=$isofile
    export iso_path
    configfile (loop)/boot/grub/loopback.cfg
}
%s`, startMarker, isoName, grubPath, endMarker)
	} else {
		grubEntry = fmt.Sprintf(`%s
menuentry "penguins-eggs: %s" --class isoboot {
    insmod part_gpt
    insmod part_msdos
    insmod ext2
    insmod btrfs
    insmod iso9660
    insmod loopback
    insmod probe

    set isofile="%s"
    search --no-floppy --set=root --file $isofile
    probe -u $root --set=rootuuid
    set imgdevpath="/dev/disk/by-uuid/$rootuuid"

    loopback loop $isofile
    linux (loop)%s %s
    initrd (loop)%s
}
%s`, startMarker, isoName, grubPath, kernelPath, kernelParams, initrdPath, endMarker)
	}

	if write {
		if os.Geteuid() != 0 {
			return fmt.Errorf("--write requires root privileges (run with sudo)")
		}
		const targetFile = "/etc/grub.d/40_custom"
		contentBytes, readErr := os.ReadFile(targetFile)
		var content string
		if readErr != nil {
			content = "#!/bin/sh\nexec tail -n +3 $0\n# Custom GRUB menu entries\n"
		} else {
			content = string(contentBytes)
		}

		if sIdx := strings.Index(content, startMarker); sIdx >= 0 {
			if eIdx := strings.Index(content[sIdx:], endMarker); eIdx >= 0 {
				endPos := sIdx + eIdx + len(endMarker)
				content = content[:sIdx] + content[endPos:]
			}
		}

		content = strings.TrimSpace(content) + "\n\n" + grubEntry + "\n"
		if err := os.WriteFile(targetFile, []byte(content), 0755); err != nil {
			return fmt.Errorf("failed to write %s: %w", targetFile, err)
		}
		fmt.Fprintf(out, "==> GRUB entry for '%s' saved to %s.\n", isoName, targetFile)
		fmt.Fprintf(out, "==> Apply changes with: %s\n", updateCmd)
		return nil
	}

	if appVersion == "" {
		appVersion = "devel"
	}
	fmt.Fprintf(out, "# penguins-eggs %s\n# Add to /etc/grub.d/40_custom or re-run with '--write'.\n# Update GRUB with: '%s'\n# File: %s (%s)\n\n%s\n",
		appVersion, updateCmd, isoName, sizeStr, grubEntry)
	return nil
}

func detectGrubUpdateCommand(rootDir string) string {
	if _, err := os.Stat(filepath.Join(rootDir, "usr/sbin/update-grub")); err == nil {
		return "sudo update-grub"
	}
	if _, err := os.Stat(filepath.Join(rootDir, "boot/grub2")); err == nil {
		return "sudo grub2-mkconfig -o /boot/grub2/grub.cfg"
	}
	return "sudo grub-mkconfig -o /boot/grub/grub.cfg"
}

func inspectISOForLoopback(isoPath string) (kernel, initrd, params string, useLoopbackCfg bool) {
	if loopCfg := extractFileFromISO(isoPath, "boot/grub/loopback.cfg"); strings.TrimSpace(loopCfg) != "" {
		return "", "", "", true
	}

	targets := []string{
		"boot/grub/grub.cfg",
		"EFI/BOOT/grub.cfg",
		"efi/boot/grub.cfg",
		"isolinux/isolinux.cfg",
		"boot/syslinux/syslinux.cfg",
		"boot/x86_64/loader/grub.cfg",
		"boot/x86_64/loader/isolinux.cfg",
	}

	for _, t := range targets {
		text := extractFileFromISO(isoPath, t)
		if strings.TrimSpace(text) != "" {
			k, i, p := parseIsoBootConfig(text)
			if k != "" {
				return k, i, p, false
			}
		}
	}

	return "/live/vmlinuz", "/live/initrd.img", "boot=live components noeject nonetworking fsck.mode=skip rootwait findiso=$isofile quiet splash", false
}

func extractFileFromISO(isoPath, innerPath string) string {
	if bsdtar, err := exec.LookPath("bsdtar"); err == nil {
		if out, err := exec.Command(bsdtar, "-O", "-xf", isoPath, innerPath).Output(); err == nil && len(out) > 0 {
			return string(out)
		}
	}
	if xorriso, err := exec.LookPath("xorriso"); err == nil {
		tmpFile := filepath.Join(os.TempDir(), fmt.Sprintf("eggs-grub40-%d.cfg", os.Getpid()))
		_ = os.Remove(tmpFile)
		defer os.Remove(tmpFile)
		cmd := exec.Command(xorriso, "-osirrox", "on", "-indev", isoPath, "-extract", "/"+strings.TrimPrefix(innerPath, "/"), tmpFile)
		if cmd.Run() == nil {
			if data, rErr := os.ReadFile(tmpFile); rErr == nil {
				return string(data)
			}
		}
	}
	return ""
}

func parseIsoBootConfig(configText string) (kernel, initrd, params string) {
	for _, rawLine := range strings.Split(configText, "\n") {
		line := strings.TrimSpace(rawLine)
		lower := strings.ToLower(line)

		switch {
		case strings.HasPrefix(lower, "linux ") || strings.HasPrefix(lower, "linuxefi ") || strings.HasPrefix(lower, "kernel "):
			if kernel == "" {
				fields := strings.Fields(line)
				if len(fields) > 1 {
					k := strings.TrimPrefix(fields[1], "/@")
					if !strings.HasPrefix(k, "/") {
						k = "/" + k
					}
					// Ignore syslinux .c32 modules (e.g. vesamenu.c32)
					if !strings.HasSuffix(strings.ToLower(k), ".c32") {
						kernel = k
						if len(fields) > 2 {
							params = strings.Join(fields[2:], " ")
						}
					}
				}
			}

		case strings.HasPrefix(lower, "append ") && params == "":
			params = strings.TrimSpace(line[len("append "):])

		case strings.HasPrefix(lower, "initrd ") || strings.HasPrefix(lower, "initrdefi "):
			if initrd == "" {
				fields := strings.Fields(line)
				if len(fields) > 1 {
					i := strings.TrimPrefix(fields[1], "/@")
					if !strings.HasPrefix(i, "/") {
						i = "/" + i
					}
					initrd = i
				}
			}
		}
	}

	if kernel == "" {
		return "", "", ""
	}
	if initrd == "" {
		initrd = "/live/initrd.img"
	}

	label := extractLabelToken(params, "")
	switch {
	case strings.Contains(params, "archisobasedir"):
		baseDir := extractParamValue(params, "archisobasedir=", "live")
		labelArg := ""
		if label != "" {
			labelArg = " archisolabel=" + label
		}
		params = fmt.Sprintf("archisobasedir=%s%s img_dev=$imgdevpath img_loop=$isofile cow_spacesize=2G", baseDir, labelArg)
	case strings.Contains(params, "misobasedir"):
		baseDir := extractParamValue(params, "misobasedir=", "live")
		labelArg := ""
		if label != "" {
			labelArg = " misolabel=" + label
		}
		params = fmt.Sprintf("misobasedir=%s%s img_dev=$imgdevpath img_loop=$isofile cow_spacesize=2G", baseDir, labelArg)
	case strings.Contains(params, "rd.live.image") || strings.Contains(params, "root=live:"):
		rootArg := "root=live:CDLABEL=" + label
		if label == "" {
			rootArg = extractParamToken(params, "root=live:", "root=live:AUTO")
		}
		liveDir := strings.TrimPrefix(extractParamValue(params, "rd.live.dir=", ""), "/")
		squashImg := extractParamValue(params, "rd.live.squashimg=", "")
		overlayFS := extractParamValue(params, "rd.live.overlay.overlayfs=", "1")
		extra := ""
		if liveDir != "" {
			extra += " rd.live.dir=" + liveDir
		}
		if squashImg != "" {
			extra += " rd.live.squashimg=" + squashImg
		}
		if overlayFS != "" {
			extra += " rd.live.overlay.overlayfs=" + overlayFS
		}
		params = fmt.Sprintf("%s rd.live.image%s iso-scan/filename=$isofile rootwait", rootArg, extra)
	case strings.Contains(params, "alpinelivelabel") || strings.Contains(params, "alpine_dev") || strings.Contains(strings.ToLower(configText), "alpine"):
		if label != "" {
			sq := extractParamValue(params, "alpinelivesquashfs=", "/mnt/live/filesystem.squashfs")
			params = fmt.Sprintf("alpinelivelabel=%s alpinelivesquashfs=%s alpine_dev=loop img_loop=$isofile modules=loop,squashfs,sd-mod,usb-storage quiet", label, sq)
		} else {
			params = "alpine_dev=loop img_loop=$isofile modules=loop,squashfs,sd-mod,usb-storage quiet"
		}
	case strings.Contains(params, "boot=casper"):
		hostArg := ""
		if h := extractParamValue(params, "hostname=", ""); h != "" {
			hostArg = " hostname=" + h
		}
		params = "boot=casper" + hostArg + " noprompt fsck.mode=skip iso-scan/filename=$isofile quiet splash"
	default:
		if !strings.Contains(params, "findiso=") {
			selinuxArg := ""
			if strings.Contains(params, "selinux=0") {
				selinuxArg = " selinux=0"
			}
			params = "boot=live components noeject nonetworking fsck.mode=skip rootwait findiso=$isofile quiet splash" + selinuxArg
		}
	}

	return kernel, initrd, params
}

func extractLabelToken(params string, fallback string) string {
	for _, tok := range strings.Fields(params) {
		for _, prefix := range []string{"archisolabel=", "misolabel=", "alpinelivelabel=", "root=live:CDLABEL=", "root=live:LABEL="} {
			if strings.HasPrefix(tok, prefix) {
				val := strings.TrimPrefix(tok, prefix)
				if val != "" {
					return val
				}
			}
		}
	}
	return fallback
}

func extractParamValue(params, prefix, fallback string) string {
	for _, tok := range strings.Fields(params) {
		if strings.HasPrefix(tok, prefix) {
			if val := strings.TrimPrefix(tok, prefix); val != "" {
				return val
			}
		}
	}
	return fallback
}

func extractParamToken(params, prefix, fallback string) string {
	for _, tok := range strings.Fields(params) {
		if strings.HasPrefix(tok, prefix) {
			return tok
		}
	}
	return fallback
}

func calculateGrubPathFromMounts(absPath string, procMounts string) string {
	if strings.TrimSpace(procMounts) == "" {
		return absPath
	}

	entries, err := sys.ParseProcMounts(strings.NewReader(procMounts))
	if err != nil || len(entries) == 0 {
		return absPath
	}

	var best sys.ProcMountEntry
	bestLen := -1

	for _, row := range entries {
		pt := row.MountPoint
		if pt == "/" {
			if bestLen < 0 {
				best = row
				bestLen = 0
			}
		} else if strings.HasPrefix(absPath, pt) && (len(absPath) == len(pt) || absPath[len(pt)] == '/') {
			if len(pt) > bestLen {
				best = row
				bestLen = len(pt)
			}
		}
	}

	if bestLen == -1 {
		return absPath
	}

	rel := absPath
	if best.MountPoint != "/" {
		rel = strings.TrimPrefix(absPath, best.MountPoint)
	}
	if !strings.HasPrefix(rel, "/") {
		rel = "/" + rel
	}

	if best.FsType == "btrfs" {
		for _, opt := range best.Options {
			if strings.HasPrefix(opt, "subvol=") {
				subvol := strings.TrimSuffix(strings.TrimPrefix(opt, "subvol="), "/")
				if subvol != "" && subvol != "/" {
					if !strings.HasPrefix(subvol, "/") {
						subvol = "/" + subvol
					}
					return subvol + rel
				}
			}
		}
	}

	return rel
}
