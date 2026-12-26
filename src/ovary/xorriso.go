package ovary

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"penguins-eggs/src/sys"
)

// XorrisoOptions configures ISO generation (hybrid BIOS/UEFI, BIOS-only, or pure-UEFI).
// IsolinuxBin, IsolinuxCat, and EfiImg are paths relative to SourceDir (as required by mkisofs),
// while Isohdpfx is the absolute host path to isohdpfx.bin.
type XorrisoOptions struct {
	SourceDir   string   // ISO staging directory (e.g., "/home/eggs/isodir")
	OutputFile  string   // Destination .iso file
	VolumeLabel string   // Dynamic ISO9660 VolID (max 32 chars for xorriso -V)
	IsolinuxBin string   // Relative to SourceDir (e.g., "isolinux/isolinux.bin")
	IsolinuxCat string   // Relative to SourceDir (e.g., "isolinux/boot.cat")
	Isohdpfx    string   // Host path (e.g., "/usr/lib/ISOLINUX/isohdpfx.bin")
	EfiImg      string   // Relative to SourceDir (e.g., "boot/grub/efi.img")
	ExtraArgs   []string // Optional extra arguments
}

// BuildXorrisoArgs assembles xorriso -as mkisofs arguments based on available bootloaders.
func BuildXorrisoArgs(opts XorrisoOptions, hasIsolinux, hasEfi bool) ([]string, error) {
	if opts.SourceDir == "" {
		return nil, errors.New("xorriso: missing SourceDir")
	}
	if opts.OutputFile == "" {
		return nil, errors.New("xorriso: missing OutputFile")
	}

	volID := opts.VolumeLabel
	if volID == "" {
		volID = FormatVolID(DetectHostIdentity("/"), "")
	} else {
		volID = SanitizeVolID(volID)
	}

	args := []string{
		"-as", "mkisofs",
		"-r",
		"-l",
		"-iso-level", "3",
		"-J",
		"-joliet-long",
		"-V", volID,
	}

	if hasIsolinux {
		args = append(args,
			"-eltorito-boot", opts.IsolinuxBin,
			"-eltorito-catalog", opts.IsolinuxCat,
			"-no-emul-boot",
			"-boot-load-size", "4",
			"-boot-info-table",
			"-isohybrid-mbr", opts.Isohdpfx,
		)
		if hasEfi {
			args = append(args,
				"-eltorito-alt-boot",
				"-e", opts.EfiImg,
				"-no-emul-boot",
				"-isohybrid-gpt-basdat",
			)
		}
	} else if hasEfi {
		// Pure UEFI (arm64, riscv64, loong64, or UEFI-only x86_64)
		args = append(args,
			"-e", opts.EfiImg,
			"-no-emul-boot",
			"-isohybrid-gpt-basdat",
		)
	}

	if len(opts.ExtraArgs) > 0 {
		args = append(args, opts.ExtraArgs...)
	}

	args = append(args, "-o", opts.OutputFile, opts.SourceDir)
	return args, nil
}

// BuildISO verifies the actual presence of bootloader files in the staging directory
// and executes xorriso directly without intermediate shells.
func BuildISO(opts XorrisoOptions) error {
	info, err := os.Stat(opts.SourceDir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("xorriso: invalid source directory: %s", opts.SourceDir)
	}

	hasIsolinux := opts.IsolinuxBin != "" &&
		opts.Isohdpfx != "" &&
		sys.RegularFileExists(filepath.Join(opts.SourceDir, opts.IsolinuxBin)) &&
		sys.RegularFileExists(opts.Isohdpfx)

	hasEfi := opts.EfiImg != "" &&
		sys.RegularFileExists(filepath.Join(opts.SourceDir, opts.EfiImg))

	args, err := BuildXorrisoArgs(opts, hasIsolinux, hasEfi)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(opts.OutputFile), 0755); err != nil {
		return fmt.Errorf("xorriso: create output directory: %w", err)
	}

	cmd := exec.Command("xorriso", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("xorriso failed: %w", err)
	}
	return nil
}
