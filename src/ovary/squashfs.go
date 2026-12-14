package ovary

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

// SquashfsOptions configures the creation of the compressed live filesystem image.
type SquashfsOptions struct {
	LiveRoot     string // Source directory (e.g., "/home/eggs/liveroot")
	DestFile     string // Output .squashfs / .sfs / .img file path
	Algorithm    string // "zstd" (default), "xz", "gzip"
	Level        int    // zstd compression level (default 3)
	ExcludesFile string // Optional file containing exclusion patterns (-ef)
}

// SquashfsCompressionArgs builds optimal compression arguments
// for the target architecture (enabling the x86 BCJ filter only on amd64/386 with xz).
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

// BuildSquashfsArgs generates the complete argument list for mksquashfs.
func BuildSquashfsArgs(opts SquashfsOptions, numCPU int, goarch string) ([]string, error) {
	if opts.LiveRoot == "" {
		return nil, errors.New("squashfs: missing LiveRoot")
	}
	if opts.DestFile == "" {
		return nil, errors.New("squashfs: missing DestFile")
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
		"-p", "dev d 0755 root root",
		"-p", "proc d 0555 root root",
		"-p", "run d 0755 root root",
		"-p", "sys d 0555 root root",
		"-p", "tmp d 1777 root root",
		"-p", "mnt d 0755 root root",
		"-p", "media d 0755 root root",
	}

	if opts.ExcludesFile != "" {
		args = append(args, "-ef", opts.ExcludesFile)
	}

	args = append(args, SquashfsCompressionArgs(opts.Algorithm, opts.Level, goarch)...)
	return args, nil
}

// BuildSquashfs executes mksquashfs in a single pass after creating the destination file's parent directory.
func BuildSquashfs(opts SquashfsOptions) error {
	args, err := BuildSquashfsArgs(opts, runtime.NumCPU(), runtime.GOARCH)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(opts.DestFile), 0755); err != nil {
		return fmt.Errorf("squashfs: create output directory: %w", err)
	}

	cmd := exec.Command("mksquashfs", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("mksquashfs failed: %w", err)
	}
	return nil
}
