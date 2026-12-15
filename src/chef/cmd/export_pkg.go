// Copyright 2026 Piero Proietti <piero.proietti@gmail.com>.
// All rights reserved.

package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"penguins-eggs/src/chef/pkg/utils"
	"penguins-eggs/src/detect"
)

var exportPkgCmd = &cobra.Command{
	Use:   "pkg",
	Short: "Export native packages (.deb, .rpm, .pkg.tar.zst, .apk) to remote server",
	Run: func(cmd *cobra.Command, args []string) {
		handleExportPkg(cleanExport)
	},
}

func init() {
	exportCmd.AddCommand(exportPkgCmd)
}

func handleExportPkg(clean bool) {
	pkgMgr, err := detect.DetectPackageManager("/", detect.DefaultPackageManagers())
	if err != nil {
		utils.Fatal("No supported package manager detected: %v", err)
	}
	mgrName := pkgMgr.Name()

	utils.LogNormal("Detected package manager: %s. Searching for relevant packages...", mgrName)

	var pattern string
	var extension string

	switch mgrName {
	case "apt":
		pattern = "penguins-chef*.deb"
		extension = ".deb"
	case "pacman":
		pattern = "penguins-chef*.pkg.tar.zst"
		extension = ".pkg.tar.zst"
	case "dnf", "zypper":
		pattern = "penguins-chef*.rpm"
		extension = ".rpm"
	case "apk":
		pattern = "penguins-chef*.apk"
		extension = ".apk"
	default:
		utils.Fatal("No specific export rule for package manager: %s", mgrName)
	}

	foundFiles, _ := filepath.Glob(pattern)
	if len(foundFiles) == 0 {
		utils.Fatal("No %s package found for export.", extension)
	}

	socketPath := "/tmp/chef-ssh-mux-pkg"
	muxOpts := fmt.Sprintf("-o ControlMaster=auto -o ControlPath=%s -o ControlPersist=2m", socketPath)

	defer func() {
		stopMuxCmd := fmt.Sprintf("ssh -O exit -o ControlPath=%s %s", socketPath, remoteUserHost)
		utils.ExecQuiet(stopMuxCmd)
		os.Remove(socketPath)
	}()

	if clean {
		utils.LogNormal("Remote cleanup of old %s packages...", extension)
		cleanCmdStr := fmt.Sprintf("rm -f %s%s", remotePkgPath, pattern)

		sshCmd := fmt.Sprintf("ssh %s %s '%s'", muxOpts, remoteUserHost, cleanCmdStr)

		if err := utils.ExecQuiet(sshCmd); err != nil {
			utils.LogNormal("Remote cleanup not needed or failed (no files found).")
		} else {
			utils.LogSuccess("Old %s packages removed from server.", extension)
		}
	}

	for _, pkg := range foundFiles {
		utils.LogNormal("Exporting: %s", pkg)
		dstStr := fmt.Sprintf("%s:%s", remoteUserHost, remotePkgPath)

		scpCmd := fmt.Sprintf("scp %s '%s' '%s'", muxOpts, pkg, dstStr)

		if err := utils.Exec(scpCmd); err != nil {
			utils.LogError("Transfer failed for %s: %v", pkg, err)
		} else {
			utils.LogSuccess("%s sent successfully.", pkg)
		}
	}
}
