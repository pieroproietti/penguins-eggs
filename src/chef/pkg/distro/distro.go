// Copyright 2026 Piero Proietti <piero.proietti@gmail.com>.
// All rights reserved.

package distro

import (
	"strings"

	"penguins-eggs/src/chef/pkg/utils"
	"penguins-eggs/src/sys"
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

func NewDistro() *Distro {
	return NewDistroAt("/")
}

func NewDistroAt(rootDir string) *Distro {
	return distroFromOSRelease(sys.ReadOSRelease(rootDir))
}

func distroFromRelease(osInfo map[string]string) *Distro {
	return distroFromOSRelease(sys.OSReleaseFromMap(osInfo))
}

func distroFromOSRelease(rel sys.OSRelease) *Distro {
	rawID := rel.Get("ID")
	d := &Distro{
		DistroID:   rawID,
		CodenameID: rel.VersionCodename,
		ReleaseID:  rel.VersionID,
	}

	switch rel.DistroFamily() {
	case "debian":
		d.FamilyID = "debian"
		d.DistroLike = "Debian"
	case "alpine":
		d.FamilyID = "alpine"
		d.DistroLike = "Alpine"
	case "arch", "manjaro":
		d.FamilyID = "archlinux"
		d.DistroLike = "Arch"
	case "fedora", "openEuler":
		d.FamilyID = "fedora"
		d.DistroLike = "Fedora"
	case "opensuse":
		d.FamilyID = "opensuse"
		d.DistroLike = "Opensuse"
	default:
		utils.LogNormal("Distro not specifically mapped (%s). Generic mode.", rawID)
		d.FamilyID = "generic"
		d.DistroLike = rawID
	}
	return d
}
