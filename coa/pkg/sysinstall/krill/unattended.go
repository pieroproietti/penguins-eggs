/*
 * penguins-eggs - Copyright (C) 2017-2026 Piero Proietti
 * Author: Piero Proietti <piero.proietti@gmail.com>
 * https://penguins-eggs.net
 *
 * This file is part of penguins-eggs.
 * Released under the GNU GPL v3 license.
 */

package krill

import (
	"fmt"
	"strings"
	"time"

	"coa/pkg/distro"
	"coa/pkg/sysinstall/krill/engine"
	"coa/pkg/utils"
)

const UnattendedPassword = "evolution"

// UnattendedOptions configures a non-interactive Krill installation flight.
type UnattendedOptions struct {
	ConfigRoot  string
	Fstype      string
	Coexist     bool
	TargetSlot  string
	Hostname    string
	NoCountdown bool
}

// RunUnattended launches a non-interactive full-disk installation with default options.
func RunUnattended(fstype string) error {
	return RunUnattendedWithOptions(UnattendedOptions{Fstype: fstype})
}

// BuildUnattendedPlan prepares and validates the installation plan for unattended execution.
func BuildUnattendedPlan(opts UnattendedOptions) (*engine.Plan, string, error) {
	configRoot := opts.ConfigRoot
	if configRoot == "" {
		configRoot = DefaultConfigRoot
	}

	cfg, err := LoadInstallerConfig(configRoot)
	if err != nil {
		return nil, "", fmt.Errorf("installer configuration not found in %s: %w", configRoot, err)
	}
	for _, w := range cfg.Warnings {
		utils.LogWarning("[krill] warning: %s", w)
	}

	censusDispatched = false
	m := initialModelWithOptions(cfg, opts.Fstype, opts.Coexist, opts.TargetSlot)
	m.userInputs[fieldUserPass].SetValue(UnattendedPassword)
	m.userInputs[fieldRootPass].SetValue(UnattendedPassword)
	if opts.Hostname != "" {
		m.userInputs[fieldHostname].SetValue(opts.Hostname)
	}

	if opts.Coexist {
		m.coexistStage = coexistInstall
		if !engine.IsUEFI() {
			return nil, "", fmt.Errorf("coexist requires the system to be booted in UEFI mode")
		}
		if err := engine.ValidateCoexistFamily(distro.NewDistro().FamilyID); err != nil {
			return nil, "", err
		}
		if espErr := m.coexistESPError(); espErr != "" {
			return nil, "", fmt.Errorf("%s", espErr)
		}

		if opts.TargetSlot == "" && len(m.candidateParts) > 0 {
			for cIdx, cp := range m.candidateParts {
				if strings.HasPrefix(cp.Label, "root") {
					m.partIdx = cIdx
					break
				}
			}
		}

		if len(m.candidateParts) == 0 || m.partIdx < 0 || m.partIdx >= len(m.candidateParts) {
			diskPath := "disk"
			if len(m.disks) > 0 && m.diskIdx >= 0 && m.diskIdx < len(m.disks) {
				diskPath = m.disks[m.diskIdx].Path
			}
			return nil, "", fmt.Errorf("no candidate root slot found on %s for Coexist installation", diskPath)
		}

		if opts.Hostname != "" {
			m.systemID = opts.Hostname
		} else {
			m.systemID = engine.GenerateSlotSystemID(m.candidateParts[m.partIdx].Path, distro.NewDistro().DistroID)
		}
		if err := engine.ValidateEFIBootloaderID(m.systemID); err != nil {
			return nil, "", err
		}
		m.userInputs[fieldHostname].SetValue(m.systemID)
	} else {
		m.diskModeIdx = 0
		if len(m.disks) == 0 || m.diskIdx < 0 || m.diskIdx >= len(m.disks) {
			return nil, "", fmt.Errorf("no installation disk available")
		}
	}

	return m.buildPlan(), m.productName, nil
}

// RunUnattendedWithOptions executes a non-interactive Krill installation directly via the engine.
func RunUnattendedWithOptions(opts UnattendedOptions) error {
	plan, productName, err := BuildUnattendedPlan(opts)
	if err != nil {
		return err
	}

	utils.LogNormal("[Krill Unattended] Installing %s", productName)
	if opts.Coexist {
		utils.LogNormal("  mode       : Coexist")
		utils.LogNormal("  device     : %s", plan.Device)
		utils.LogNormal("  root slot  : %s (ID: %s)", plan.TargetPartition, plan.EFIBootloaderID)
		utils.LogNormal("  ESP        : %s", plan.EspPartition)
		utils.LogNormal("  source     : %s", plan.UnpackSource)
	} else {
		utils.LogNormal("  mode       : Erase disk (ALL DATA WILL BE ERASED)")
		utils.LogNormal("  device     : %s", plan.Device)
	}
	utils.LogNormal("  filesystem : %s, swap: %s", plan.FsType, plan.Swap)
	utils.LogNormal("  user       : %s, hostname: %s", plan.Login, plan.Hostname)

	if !opts.NoCountdown {
		countdown := 3
		utils.LogWarning("Starting unattended installation in %d seconds (Ctrl+C to cancel)...", countdown)
		for i := countdown; i > 0; i-- {
			time.Sleep(time.Second)
		}
	}

	return engine.Run(plan, func(ev engine.Event) {
		if ev.Index >= ev.Total {
			utils.LogSuccess("[Krill] %s", ev.Message)
			return
		}
		utils.LogNormal("[Krill %2d/%2d] %s", ev.Index+1, ev.Total, ev.Message)
	})
}
