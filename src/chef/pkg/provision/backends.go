package provision

import (
	"encoding/xml"
	"fmt"
	"strings"
)

// NormalizePkgManager maps canonical package manager names and legacy distribution
// family aliases to the canonical package manager identifier ("apt", "pacman", "dnf", "zypper", "apk").
func NormalizePkgManager(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "apt", "debian", "ubuntu", "devuan", "openkylin":
		return "apt"
	case "pacman", "arch", "archlinux", "manjaro":
		return "pacman"
	case "dnf", "fedora", "rhel", "openeuler":
		return "dnf"
	case "zypper", "opensuse", "suse":
		return "zypper"
	case "apk", "alpine":
		return "apk"
	default:
		return strings.ToLower(strings.TrimSpace(name))
	}
}

// canonicalProfileKey normalizes a recipe profile key (including optional ":init" or "/init"
// subprofile suffixes) from legacy distro family names to canonical package manager names.
func canonicalProfileKey(key string) (pkgMgr string, initName string, wasLegacy bool) {
	trimmed := strings.TrimSpace(key)
	base := trimmed
	if idx := strings.IndexAny(trimmed, ":/"); idx != -1 {
		base = trimmed[:idx]
		initName = strings.TrimSpace(trimmed[idx+1:])
	}
	norm := NormalizePkgManager(base)
	return norm, initName, norm != strings.ToLower(strings.TrimSpace(base))
}

func formatProfileKey(pkgMgr, initName string) string {
	if initName == "" {
		return pkgMgr
	}
	return pkgMgr + ":" + initName
}

// Package and init adapters are independent: the detected package manager selects
// package operations, while the running init selects service operations.
type packageBackend interface {
	prepare() []string
	availability(string) []string
	validateAvailability(string) error
	installed(string) []string
	isInstalled(string) bool
	install([]string) []string
	validateRepository(File) error
}

func packagesFor(pkgMgr string) (packageBackend, error) {
	switch NormalizePkgManager(pkgMgr) {
	case "apt":
		return aptBackend{}, nil
	case "pacman":
		return pacmanBackend{}, nil
	case "dnf":
		return dnfBackend{}, nil
	case "zypper":
		return zypperBackend{}, nil
	case "apk":
		return apkBackend{}, nil
	default:
		return nil, fmt.Errorf("unsupported package backend %q", pkgMgr)
	}
}

type aptBackend struct{}

func (aptBackend) prepare() []string                { return []string{"apt-get", "update", "--error-on=any"} }
func (aptBackend) availability(pkg string) []string { return []string{"apt-cache", "policy", pkg} }
func (aptBackend) installed(pkg string) []string {
	return []string{"dpkg-query", "-W", "-f=${Status}", pkg}
}
func (aptBackend) isInstalled(out string) bool {
	return strings.TrimSpace(out) == "install ok installed"
}
func (aptBackend) install(pkgs []string) []string {
	return append([]string{"apt-get", "install", "-y", "--"}, pkgs...)
}
func (aptBackend) validateAvailability(out string) error {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Candidate:") {
			candidate := strings.TrimSpace(strings.TrimPrefix(line, "Candidate:"))
			if candidate != "" && candidate != "(none)" {
				return nil
			}
		}
	}
	return fmt.Errorf("no install candidate in configured repositories")
}
func (aptBackend) validateRepository(f File) error {
	if !strings.HasPrefix(f.Path, "/etc/apt/sources.list.d/") || strings.Contains(strings.TrimPrefix(f.Path, "/etc/apt/sources.list.d/"), "/") || (!strings.HasSuffix(f.Path, ".sources") && !strings.HasSuffix(f.Path, ".list")) {
		return fmt.Errorf("unsupported APT repository file %q", f.Path)
	}
	return nil
}

type pacmanBackend struct{}

func (pacmanBackend) prepare() []string                { return []string{"pacman", "-Syu", "--noconfirm"} }
func (pacmanBackend) availability(pkg string) []string { return []string{"pacman", "-Si", pkg} }
func (pacmanBackend) installed(pkg string) []string    { return []string{"pacman", "-Q", pkg} }
func (pacmanBackend) isInstalled(out string) bool      { return strings.TrimSpace(out) != "" }
func (pacmanBackend) install(pkgs []string) []string {
	return append([]string{"pacman", "-S", "--needed", "--noconfirm", "--"}, pkgs...)
}
func (pacmanBackend) validateAvailability(out string) error {
	if strings.TrimSpace(out) == "" {
		return fmt.Errorf("empty repository response")
	}
	return nil
}
func (pacmanBackend) validateRepository(f File) error {
	return fmt.Errorf("adding pacman repositories is not implemented: %q", f.Path)
}

// DNF's repoquery can succeed without matches; use a marker so diagnostic
// output from CombinedOutput cannot be mistaken for an available package.
type dnfBackend struct{}

func (dnfBackend) prepare() []string { return []string{"dnf", "--refresh", "makecache"} }
func (dnfBackend) availability(pkg string) []string {
	return []string{"dnf", "-q", "repoquery", "--available", "--queryformat", "chef-package:%{name}\\n", pkg}
}
func (dnfBackend) validateAvailability(out string) error {
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "chef-package:") && identifier.MatchString(strings.TrimPrefix(line, "chef-package:")) {
			return nil
		}
	}
	return fmt.Errorf("no install candidate in configured repositories")
}
func (dnfBackend) installed(pkg string) []string {
	return []string{"rpm", "-q", "--queryformat", "%{NAME}\n", pkg}
}
func (dnfBackend) isInstalled(out string) bool { return strings.TrimSpace(out) != "" }
func (dnfBackend) install(pkgs []string) []string {
	// DNF5 rejects the end-of-options separator for install.
	return append([]string{"dnf", "install", "-y"}, pkgs...)
}
func (dnfBackend) validateRepository(f File) error {
	if !strings.HasPrefix(f.Path, "/etc/yum.repos.d/") || strings.Contains(strings.TrimPrefix(f.Path, "/etc/yum.repos.d/"), "/") || !strings.HasSuffix(f.Path, ".repo") {
		return fmt.Errorf("unsupported DNF repository file %q", f.Path)
	}
	return nil
}

type zypperBackend struct{}

func (zypperBackend) prepare() []string {
	return []string{"zypper", "--non-interactive", "--gpg-auto-import-keys", "refresh"}
}
func (zypperBackend) availability(pkg string) []string {
	return []string{"zypper", "--non-interactive", "--xmlout", "--no-refresh", "search", "--match-exact", "--case-sensitive", "--details", "--type", "package", pkg}
}
func (zypperBackend) validateAvailability(out string) error {
	var result struct {
		XMLName   xml.Name `xml:"stream"`
		Solvables []struct {
			Kind       string `xml:"kind,attr"`
			Name       string `xml:"name,attr"`
			Repository string `xml:"repository,attr"`
		} `xml:"search-result>solvable-list>solvable"`
	}
	if err := xml.Unmarshal([]byte(out), &result); err != nil {
		return fmt.Errorf("invalid zypper search response: %w", err)
	}
	for _, pkg := range result.Solvables {
		if pkg.Kind == "package" && identifier.MatchString(pkg.Name) && pkg.Repository != "" && pkg.Repository != "@System" && pkg.Repository != "(System Packages)" {
			return nil
		}
	}
	return fmt.Errorf("no install candidate in configured repositories")
}
func (zypperBackend) installed(pkg string) []string { return dnfBackend{}.installed(pkg) }
func (zypperBackend) isInstalled(out string) bool   { return dnfBackend{}.isInstalled(out) }
func (zypperBackend) install(pkgs []string) []string {
	return append([]string{"zypper", "--non-interactive", "install"}, pkgs...)
}
func (zypperBackend) validateRepository(f File) error {
	if !strings.HasPrefix(f.Path, "/etc/zypp/repos.d/") || strings.Contains(strings.TrimPrefix(f.Path, "/etc/zypp/repos.d/"), "/") || !strings.HasSuffix(f.Path, ".repo") {
		return fmt.Errorf("unsupported Zypper repository file %q", f.Path)
	}
	return nil
}

type apkBackend struct{}

func (apkBackend) prepare() []string                { return []string{"apk", "update"} }
func (apkBackend) availability(pkg string) []string { return []string{"apk", "policy", pkg} }
func (apkBackend) validateAvailability(out string) error {
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "    ") {
			src := strings.TrimSpace(line)
			if src != "" &&
				src != "lib/apk/db/installed" &&
				src != "/lib/apk/db/installed" &&
				src != "etc/apk/world" &&
				src != "/etc/apk/world" {
				return nil
			}
		}
	}
	return fmt.Errorf("no install candidate in configured repositories")
}
func (apkBackend) installed(pkg string) []string {
	return []string{"apk", "info", "-e", pkg}
}
func (apkBackend) isInstalled(out string) bool { return strings.TrimSpace(out) != "" }
func (apkBackend) install(pkgs []string) []string {
	return append([]string{"apk", "add", "--"}, pkgs...)
}
func (apkBackend) validateRepository(f File) error {
	if f.Path == "/etc/apk/repositories" {
		return nil
	}
	if strings.HasPrefix(f.Path, "/etc/apk/repositories.d/") &&
		!strings.Contains(strings.TrimPrefix(f.Path, "/etc/apk/repositories.d/"), "/") &&
		strings.HasSuffix(f.Path, ".list") {
		return nil
	}
	return fmt.Errorf("unsupported APK repository file %q", f.Path)
}

type initBackend interface {
	check(string) []string
	enable(string) []string
	isEnabled(service, out string) bool
}

func initFor(name string) (initBackend, error) {
	switch name {
	case "systemd":
		return systemdBackend{}, nil
	case "openrc":
		return openrcBackend{}, nil
	default:
		return nil, fmt.Errorf("unsupported init backend %q", name)
	}
}

type systemdBackend struct{}

func (systemdBackend) check(service string) []string {
	return []string{"systemctl", "is-enabled", service}
}
func (systemdBackend) enable(service string) []string {
	return []string{"systemctl", "enable", service}
}
func (systemdBackend) isEnabled(_, out string) bool { return strings.TrimSpace(out) == "enabled" }

type openrcBackend struct{}

func (openrcBackend) check(_ string) []string {
	return []string{"rc-update", "show", "default"}
}
func (openrcBackend) enable(service string) []string {
	return []string{"rc-update", "add", service, "default"}
}
func (openrcBackend) isEnabled(service, out string) bool {
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(line, "|", 2)
		if len(parts) == 2 && strings.TrimSpace(parts[0]) == service {
			return true
		}
	}
	return false
}
