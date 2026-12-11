package ovary

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"penguins-eggs/src/sys"
)

// XorrisoOptions configura la generazione della ISO (ibrida BIOS/UEFI, solo BIOS o pure-UEFI).
// IsolinuxBin, IsolinuxCat ed EfiImg sono percorsi relativi a SourceDir (come richiesto da mkisofs),
// mentre Isohdpfx è il percorso assoluto sull'host a isohdpfx.bin.
type XorrisoOptions struct {
	SourceDir   string   // Directory di staging ISO (es. "/home/eggs/isodir")
	OutputFile  string   // File .iso di destinazione
	VolumeLabel string   // VolID ISO9660 dinamico (max 32 char per xorriso -V)
	IsolinuxBin string   // Relativo a SourceDir (es. "isolinux/isolinux.bin")
	IsolinuxCat string   // Relativo a SourceDir (es. "isolinux/boot.cat")
	Isohdpfx    string   // Percorso host (es. "/usr/lib/ISOLINUX/isohdpfx.bin")
	EfiImg      string   // Relativo a SourceDir (es. "boot/grub/efi.img")
	ExtraArgs   []string // Argomenti aggiuntivi opzionali
}

// BuildXorrisoArgs assembla gli argomenti xorriso -as mkisofs in base ai bootloader presenti.
func BuildXorrisoArgs(opts XorrisoOptions, hasIsolinux, hasEfi bool) ([]string, error) {
	if opts.SourceDir == "" {
		return nil, errors.New("xorriso: SourceDir mancante")
	}
	if opts.OutputFile == "" {
		return nil, errors.New("xorriso: OutputFile mancante")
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
		// Pure UEFI (arm64, riscv64 o x86_64 UEFI-only)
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

// BuildISO verifica la presenza effettiva dei file bootloader nella directory di staging
// ed esegue xorriso senza passare da shell intermedie.
func BuildISO(opts XorrisoOptions) error {
	info, err := os.Stat(opts.SourceDir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("xorriso: directory sorgente non valida: %s", opts.SourceDir)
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
		return fmt.Errorf("xorriso: creazione directory output: %w", err)
	}

	cmd := exec.Command("xorriso", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("xorriso fallito: %w", err)
	}
	return nil
}
