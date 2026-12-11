// Copyright 2026 Piero Proietti <piero.proietti@gmail.com>.
// All rights reserved.

package distro

import (
	"bufio"
	"os"
	"strings"

	"penguins-eggs/src/chef/pkg/utils"
)

type Distro struct {
	DistroID   string
	CodenameID string
	ReleaseID  string
	FamilyID   string
	DistroLike string
}

// Identity returns the distribution name used to identify generated artifacts.
// It follows penguins-eggs naming rules: ID and VERSION_CODENAME are lower-case,
// spaces become dashes, and VERSION_ID is used when no codename is available.
func (d *Distro) Identity() string {
	distroName := strings.ToLower(strings.ReplaceAll(d.DistroID, " ", "-"))
	codeName := strings.ToLower(strings.ReplaceAll(d.CodenameID, " ", "-"))
	if codeName == "" {
		codeName = strings.ToLower(strings.ReplaceAll(d.ReleaseID, " ", "-"))
	}
	if codeName == "" {
		return distroName
	}
	if distroName == "" {
		return codeName
	}
	return distroName + "-" + codeName
}

func parseOsRelease() map[string]string {
	info := make(map[string]string)
	file, err := os.Open("/etc/os-release")
	if err != nil {
		return info
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, "=") {
			parts := strings.SplitN(line, "=", 2)
			key := parts[0]
			val := strings.Trim(parts[1], `"'`)
			info[key] = val
		}
	}
	return info
}

func NewDistro() *Distro {
	return distroFromRelease(parseOsRelease())
}

func distroFromRelease(osInfo map[string]string) *Distro {

	rawID := strings.ToLower(osInfo["ID"])
	rawLike := strings.ToLower(osInfo["ID_LIKE"])
	if rawLike == "" {
		rawLike = strings.ToLower(osInfo["LIKE_ID"])
	}
	likes := strings.Fields(rawLike)

	d := &Distro{
		DistroID:   osInfo["ID"],
		CodenameID: osInfo["VERSION_CODENAME"],
		ReleaseID:  osInfo["VERSION_ID"],
	}

	candidates := append([]string{rawID}, likes...)

	for _, c := range candidates {
		switch c {
		case "debian", "ubuntu", "devuan", "openkylin":
			d.FamilyID = "debian"
			d.DistroLike = "Debian"
			return d

		case "alpine":
			d.FamilyID = "alpine"
			d.DistroLike = "Alpine"
			return d

		case "arch", "archlinux", "manjaro":
			d.FamilyID = "archlinux"
			d.DistroLike = "Arch"
			return d

		case "fedora", "rhel":
			d.FamilyID = "fedora"
			d.DistroLike = "Fedora"
			return d

		case "opensuse", "opensuse-leap", "opensuse-tumbleweed", "opensuse-slowroll", "suse":
			d.FamilyID = "opensuse"
			d.DistroLike = "Opensuse"
			return d
		}
	}

	utils.LogNormal("Distro not specifically mapped (%s). Generic mode.", osInfo["ID"])
	d.FamilyID = "generic"
	d.DistroLike = osInfo["ID"]
	return d
}
