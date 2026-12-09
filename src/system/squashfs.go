package system

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
)

const squashfsBlockSize = "1M"

// SquashfsOptions configura la creazione dell'immagine compressa del filesystem live.
type SquashfsOptions struct {
	LiveRoot     string // Directory sorgente (es. "/home/eggs/liveroot")
	DestFile     string // Percorso file .squashfs / .sfs / .img di output
	Algorithm    string // "zstd" (default), "xz", "gzip"
	Level        int    // Livello compressione zstd (default 3)
	ExcludesFile string // File opzionale con pattern di esclusione (-ef)
}

// SquashfsCompressionArgs costruisce gli argomenti di compressione ottimali
// per l'architettura target (abilitando il filtro BCJ x86 solo su amd64/386 con xz).
func SquashfsCompressionArgs(algo string, level int, goarch string) []string {
	if algo == "" {
		algo = "zstd"
	}
	if level <= 0 {
		level = 3
	}

	switch algo {
	case "zstd":
		return []string{"-comp", "zstd", "-Xcompression-level", strconv.Itoa(level)}
	case "xz":
		args := []string{"-comp", "xz"}
		if goarch == "amd64" || goarch == "386" {
			args = append(args, "-Xbcj", "x86")
		}
		return append(args, "-Xdict-size", squashfsBlockSize)
	case "gzip":
		return []string{"-comp", "gzip"}
	default:
		return []string{"-comp", algo}
	}
}

// BuildSquashfsArgs genera la lista completa di argomenti per mksquashfs.
func BuildSquashfsArgs(opts SquashfsOptions, numCPU int, goarch string) ([]string, error) {
	if opts.LiveRoot == "" {
		return nil, errors.New("squashfs: LiveRoot mancante")
	}
	if opts.DestFile == "" {
		return nil, errors.New("squashfs: DestFile mancante")
	}
	if numCPU <= 0 {
		numCPU = 1
	}

	args := []string{
		opts.LiveRoot,
		opts.DestFile,
		"-no-xattrs",
		"-b", squashfsBlockSize,
		"-processors", strconv.Itoa(numCPU),
		"-noappend",
		"-progress",
		"-wildcards",
		"-p", "mnt d 0755 root root",
		"-p", "media d 0755 root root",
	}

	if opts.ExcludesFile != "" {
		args = append(args, "-ef", opts.ExcludesFile)
	}

	args = append(args, SquashfsCompressionArgs(opts.Algorithm, opts.Level, goarch)...)
	return args, nil
}

// BuildSquashfs esegue mksquashfs creando prima la directory padre del file di destinazione.
func BuildSquashfs(opts SquashfsOptions) error {
	args, err := BuildSquashfsArgs(opts, runtime.NumCPU(), runtime.GOARCH)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(opts.DestFile), 0755); err != nil {
		return fmt.Errorf("squashfs: creazione directory output: %w", err)
	}

	cmd := exec.Command("mksquashfs", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("mksquashfs fallito: %w", err)
	}
	return nil
}
