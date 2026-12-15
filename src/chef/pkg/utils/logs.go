// Copyright 2026 Piero Proietti <piero.proietti@gmail.com>.
// All rights reserved.

package utils

import (
	"fmt"
	"os"
)

const (
	ColorCyan  = "\033[36m"
	ColorReset = "\033[0m"
)

// DisableColors allows disabling color output.
var DisableColors bool

func init() {
	stat, err := os.Stderr.Stat()
	if err != nil || (stat.Mode()&os.ModeCharDevice) == 0 {
		DisableColors = true
	}
}

func colorize(colorCode string) string {
	if DisableColors {
		return ""
	}
	return colorCode
}

// LogNormal prints an informational message with the [chef] tag to stderr.
func LogNormal(format string, a ...interface{}) {
	msg := fmt.Sprintf(format, a...)
	fmt.Fprintf(os.Stderr, "%s[chef]%s %s\n", colorize(ColorCyan), colorize(ColorReset), msg)
}
