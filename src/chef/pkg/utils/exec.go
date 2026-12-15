package utils

import (
	"os"
	"os/exec"
)

func ensureRootPath() {
	if os.Geteuid() != 0 {
		return
	}

	const rootPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

	if os.Getenv("PATH") != rootPath {
		os.Setenv("PATH", rootPath)
	}
}

// Exec executes a shell command and displays real-time output in the terminal.
func Exec(command string) error {
	ensureRootPath()

	cmd := exec.Command("sh", "-c", command)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
