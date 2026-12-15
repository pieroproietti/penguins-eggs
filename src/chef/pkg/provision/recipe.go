// Package provision implements the experimental declarative execution engine.
package provision

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Recipe profiles are complete, explicit definitions keyed by package manager
// ("apt", "pacman", "dnf", "zypper", "apk"), with optional ":init" subprofiles
// (e.g. "apt:systemd", "apk:openrc").
type Recipe struct {
	Version     int                `yaml:"version"`
	Name        string             `yaml:"name"`
	Description string             `yaml:"description,omitempty"`
	Hostname    string             `yaml:"hostname"`
	Include     []string           `yaml:"include"`
	Profiles    map[string]Profile `yaml:"profiles"`
	Sysroot     string             `yaml:"sysroot"`
	baseDir     string
	sourcePath  string
	sysroots    []string
}

type Profile struct {
	Repositories  []File   `yaml:"repositories"`
	Packages      []string `yaml:"packages"`
	Files         []File   `yaml:"files"`
	Services      []string `yaml:"services"`
	DefaultTarget string   `yaml:"default_target"`
}

type File struct {
	Path    string `yaml:"path"`
	Content string `yaml:"content"`
}

func Load(r io.Reader) (Recipe, error) {
	var recipe Recipe
	d := yaml.NewDecoder(r)
	d.KnownFields(true)
	if err := d.Decode(&recipe); err != nil {
		return recipe, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return recipe, fmt.Errorf("expected a single YAML document")
	}
	if recipe.Version != 1 || strings.TrimSpace(recipe.Name) == "" || (len(recipe.Profiles) == 0 && len(recipe.Include) == 0) {
		return recipe, fmt.Errorf("recipe requires version: 1, a name and profiles or include")
	}
	if f, ok := r.(*os.File); ok {
		absPath, err := filepath.Abs(f.Name())
		if err != nil {
			return recipe, err
		}
		recipe.sourcePath = filepath.Clean(absPath)
		recipe.baseDir = filepath.Dir(recipe.sourcePath)
	}
	return recipe, nil
}

// normalizeProfilesMap canonicalizes profile keys (e.g., trimming whitespace,
// lowercasing, and normalizing "apt/systemd" or "apt:systemd" to "apt:systemd").
func normalizeProfilesMap(in map[string]Profile) map[string]Profile {
	out := make(map[string]Profile, len(in))
	if len(in) == 0 {
		return out
	}

	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, rawKey := range keys {
		pkgMgr, initName := parseProfileKey(rawKey)
		targetKey := formatProfileKey(pkgMgr, initName)
		if existing, ok := out[targetKey]; ok {
			out[targetKey] = mergeProfiles(existing, in[rawKey])
		} else {
			out[targetKey] = in[rawKey]
		}
	}
	return out
}

// Resolve resolves all included recipes recursively, merging repositories, packages,
// files (with child override), services and default target into a unified recipe
// with canonical package-manager profile keys.
func (r Recipe) Resolve() (Recipe, error) {
	inStack := map[string]bool{}
	if r.sourcePath != "" {
		inStack[r.sourcePath] = true
	}
	return r.resolve(inStack)
}

func (r Recipe) resolve(inStack map[string]bool) (Recipe, error) {
	if r.Sysroot != "" && !filepath.IsAbs(r.Sysroot) && r.baseDir != "" {
		r.Sysroot = filepath.Join(r.baseDir, r.Sysroot)
	}
	if len(r.Include) == 0 {
		r.Profiles = normalizeProfilesMap(r.Profiles)
		return r, nil
	}

	merged := Recipe{
		Version:     r.Version,
		Name:        r.Name,
		Description: r.Description,
		Hostname:    r.Hostname,
		Profiles:    make(map[string]Profile),
		Sysroot:     r.Sysroot,
		baseDir:     r.baseDir,
		sourcePath:  r.sourcePath,
	}

	for _, inc := range r.Include {
		incPath := inc
		if !filepath.IsAbs(incPath) {
			if r.baseDir == "" {
				return r, fmt.Errorf("relative include %q requires loading the recipe from a file", inc)
			}
			incPath = filepath.Join(r.baseDir, incPath)
		}
		incPath = filepath.Clean(incPath)
		if inStack[incPath] {
			return r, fmt.Errorf("circular include detected: %s", incPath)
		}
		inStack[incPath] = true

		f, err := os.Open(incPath)
		if err != nil {
			delete(inStack, incPath)
			return r, fmt.Errorf("failed to open included recipe %q: %w", inc, err)
		}
		parent, err := Load(f)
		f.Close()
		if err != nil {
			delete(inStack, incPath)
			return r, fmt.Errorf("failed to parse included recipe %q: %w", inc, err)
		}

		resolvedParent, err := parent.resolve(inStack)
		delete(inStack, incPath)
		if err != nil {
			return r, err
		}

		merged = mergeRecipes(merged, resolvedParent)
	}

	merged = mergeRecipes(merged, r)
	merged.Include = nil
	return merged, nil
}

func mergeRecipes(base, override Recipe) Recipe {
	baseProfiles := normalizeProfilesMap(base.Profiles)
	overrideProfiles := normalizeProfilesMap(override.Profiles)

	res := Recipe{
		Version:     base.Version,
		Name:        base.Name,
		Description: base.Description,
		Hostname:    base.Hostname,
		Profiles:    make(map[string]Profile, len(baseProfiles)+len(overrideProfiles)),
		Sysroot:     base.Sysroot,
		baseDir:     base.baseDir,
	}
	if override.Version != 0 {
		res.Version = override.Version
	}
	if override.Name != "" {
		res.Name = override.Name
	}
	if override.Description != "" {
		res.Description = override.Description
	}
	if override.Hostname != "" {
		res.Hostname = override.Hostname
	}
	if override.Sysroot != "" {
		res.Sysroot = override.Sysroot
	}
	if override.baseDir != "" {
		res.baseDir = override.baseDir
	}

	for k, v := range baseProfiles {
		res.Profiles[k] = v
	}
	for k, v := range overrideProfiles {
		if existing, ok := res.Profiles[k]; ok {
			res.Profiles[k] = mergeProfiles(existing, v)
		} else {
			res.Profiles[k] = v
		}
	}
	return res
}

func mergeProfiles(base, override Profile) Profile {
	res := Profile{
		DefaultTarget: base.DefaultTarget,
	}
	if override.DefaultTarget != "" {
		res.DefaultTarget = override.DefaultTarget
	}

	repoMap := make(map[string]int)
	for _, repo := range base.Repositories {
		repoMap[repo.Path] = len(res.Repositories)
		res.Repositories = append(res.Repositories, repo)
	}
	for _, repo := range override.Repositories {
		if idx, found := repoMap[repo.Path]; found {
			res.Repositories[idx] = repo
		} else {
			repoMap[repo.Path] = len(res.Repositories)
			res.Repositories = append(res.Repositories, repo)
		}
	}

	seenPkg := make(map[string]bool)
	for _, pkg := range base.Packages {
		key := normalizePackageSpec(pkg)
		if !seenPkg[key] {
			seenPkg[key] = true
			res.Packages = append(res.Packages, key)
		}
	}
	for _, pkg := range override.Packages {
		key := normalizePackageSpec(pkg)
		if !seenPkg[key] {
			seenPkg[key] = true
			res.Packages = append(res.Packages, key)
		}
	}

	fileMap := make(map[string]int)
	for _, f := range base.Files {
		fileMap[f.Path] = len(res.Files)
		res.Files = append(res.Files, f)
	}
	for _, f := range override.Files {
		if idx, found := fileMap[f.Path]; found {
			res.Files[idx] = f
		} else {
			fileMap[f.Path] = len(res.Files)
			res.Files = append(res.Files, f)
		}
	}

	seenSvc := make(map[string]bool)
	for _, svc := range base.Services {
		if !seenSvc[svc] {
			seenSvc[svc] = true
			res.Services = append(res.Services, svc)
		}
	}
	for _, svc := range override.Services {
		if !seenSvc[svc] {
			seenSvc[svc] = true
			res.Services = append(res.Services, svc)
		}
	}

	return res
}

var (
	identifier    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.+@:-]*$`)
	hostnameRegex = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
)

func isCostume(r Recipe) bool {
	if r.Hostname != "" {
		return true
	}
	clean := filepath.ToSlash(r.baseDir)
	return strings.Contains("/"+clean+"/", "/costumes/")
}

func hasTargetProfile(r Recipe, pkgMgr, init string) bool {
	if _, ok := r.Profiles[pkgMgr]; ok {
		return true
	}
	_, hasSub := r.Profiles[formatProfileKey(pkgMgr, init)]
	return hasSub
}

// BuildMany resolves and merges one or more recipes in selection order into a
// single atomic provisioning Plan for the target package manager and init system.
func BuildMany(recipes []Recipe, pkgMgr, init string) (Plan, error) {
	pkgMgr = strings.ToLower(strings.TrimSpace(pkgMgr))
	init = strings.ToLower(strings.TrimSpace(init))
	if len(recipes) == 0 {
		return Plan{PkgManager: pkgMgr, Init: init}, fmt.Errorf("at least one recipe is required")
	}
	if len(recipes) == 1 {
		return Build(recipes[0], pkgMgr, init)
	}

	combined := Recipe{
		Version:  1,
		Profiles: make(map[string]Profile),
	}
	var names []string
	seenSysroot := make(map[string]bool)
	var sysroots []string

	for _, r := range recipes {
		resolved, err := r.Resolve()
		if err != nil {
			return Plan{Name: r.Name, PkgManager: pkgMgr, Init: init}, err
		}
		if !hasTargetProfile(resolved, pkgMgr, init) {
			return Plan{Name: resolved.Name, PkgManager: pkgMgr, Init: init}, fmt.Errorf("recipe %q: no explicit profile for %q", resolved.Name, pkgMgr)
		}
		if resolved.Hostname == "" && isCostume(resolved) {
			resolved.Hostname = resolved.Name
		}
		names = append(names, resolved.Name)
		if resolved.Sysroot != "" {
			source := resolved.Sysroot
			if !filepath.IsAbs(source) {
				if resolved.baseDir == "" {
					return Plan{Name: resolved.Name, PkgManager: pkgMgr, Init: init}, fmt.Errorf("relative sysroot requires loading the recipe from a file")
				}
				source = filepath.Join(resolved.baseDir, source)
			}
			cleanSource := filepath.Clean(source)
			if !seenSysroot[cleanSource] {
				seenSysroot[cleanSource] = true
				sysroots = append(sysroots, cleanSource)
			}
		}
		combined = mergeRecipes(combined, resolved)
	}

	combined.Name = strings.Join(names, " + ")
	combined.baseDir = ""
	combined.sourcePath = ""
	combined.Include = nil
	if len(sysroots) == 1 {
		combined.Sysroot = sysroots[0]
	} else if len(sysroots) > 1 {
		combined.Sysroot = ""
		combined.sysroots = sysroots
	}
	return Build(combined, pkgMgr, init)
}

// Build validates the whole selected profile before creating any operation.
// pkgMgr must be a canonical package manager identifier ("apt", "pacman", "dnf", "zypper", "apk").
func Build(recipe Recipe, pkgMgr, init string) (Plan, error) {
	pkgMgr = strings.ToLower(strings.TrimSpace(pkgMgr))
	init = strings.ToLower(strings.TrimSpace(init))
	resolved, err := recipe.Resolve()
	if err != nil {
		return Plan{Name: recipe.Name, PkgManager: pkgMgr, Init: init}, err
	}
	recipe = resolved
	plan := Plan{Name: recipe.Name, PkgManager: pkgMgr, Init: init}
	profile, ok := recipe.Profiles[pkgMgr]
	if subProfile, hasSub := recipe.Profiles[formatProfileKey(pkgMgr, init)]; hasSub {
		if ok {
			profile = mergeProfiles(profile, subProfile)
		} else {
			profile = subProfile
			ok = true
		}
	}
	if !ok {
		return plan, fmt.Errorf("no explicit profile for %q", pkgMgr)
	}
	backend, err := packagesFor(pkgMgr)
	if err != nil {
		return plan, err
	}
	hostname := recipe.Hostname
	if hostname == "" && isCostume(recipe) {
		hostname = recipe.Name
	}
	_, initErr := initFor(init)
	if profile.DefaultTarget != "" && (!identifier.MatchString(profile.DefaultTarget) || !strings.HasSuffix(profile.DefaultTarget, ".target")) {
		return plan, fmt.Errorf("invalid default target %q", profile.DefaultTarget)
	}
	paths := map[string]bool{}
	for _, f := range append(append([]File{}, profile.Repositories...), profile.Files...) {
		if !filepath.IsAbs(f.Path) || filepath.Clean(f.Path) != f.Path || f.Path == "/" || paths[f.Path] {
			return plan, fmt.Errorf("invalid or duplicate file path %q", f.Path)
		}
		paths[f.Path] = true
	}
	for path := range paths {
		for parent := filepath.Dir(path); parent != "/"; parent = filepath.Dir(parent) {
			if paths[parent] {
				return plan, fmt.Errorf("managed file %q is a parent of %q", parent, path)
			}
		}
	}
	for _, f := range profile.Repositories {
		if err := backend.validateRepository(f); err != nil {
			return plan, err
		}
	}
	for _, rawPkg := range profile.Packages {
		if _, _, err := parsePackageSpec(rawPkg); err != nil {
			return plan, err
		}
	}
	for _, name := range profile.Services {
		if !identifier.MatchString(name) {
			return plan, fmt.Errorf("invalid package or service name %q", name)
		}
	}
	for _, f := range profile.Repositories {
		plan.Steps = append(plan.Steps, Step{ID: "repository:" + f.Path, Phase: "repositories", File: &f})
	}
	seen := map[string]bool{}
	var packages []string
	var packageGroups [][]string
	for _, rawPkg := range profile.Packages {
		candidates, _, _ := parsePackageSpec(rawPkg)
		if pkgMgr == "apt" && init != "systemd" {
			var filtered []string
			for _, c := range candidates {
				if !isSystemdSpecificPackage(c) {
					filtered = append(filtered, c)
				}
			}
			if len(filtered) == 0 {
				continue
			}
			candidates = filtered
		}
		canonical := strings.Join(candidates, " | ")
		if seen[canonical] {
			continue
		}
		seen[canonical] = true
		packages = append(packages, canonical)
		packageGroups = append(packageGroups, candidates)
	}
	if len(packages) > 0 || len(profile.Repositories) > 0 {
		plan.Steps = append(plan.Steps, Step{ID: "repositories:prepare", Phase: "repositories", Command: backend.prepare()})
	}
	for _, group := range packageGroups {
		if len(group) == 1 {
			pkg := group[0]
			plan.Steps = append(plan.Steps, Step{ID: "available:" + pkg, Phase: "repositories", Availability: backend.availability(pkg)})
		} else {
			plan.Steps = append(plan.Steps, Step{ID: "available:" + strings.Join(group, "|"), Phase: "repositories", Alternatives: group})
		}
	}
	// Verify availability of ALL targets before installing any of them. Install
	// one package transaction, but retain individual checks and verification.
	if len(packages) > 0 {
		plan.Steps = append(plan.Steps, Step{ID: "packages:install", Phase: "packages", Packages: packages})
	}
	for _, f := range profile.Files {
		plan.Steps = append(plan.Steps, Step{ID: "file:" + f.Path, Phase: "configuration", File: &f})
	}
	if hostname != "" {
		if !hostnameRegex.MatchString(hostname) {
			return plan, fmt.Errorf("invalid hostname %q", hostname)
		}
		plan.Steps = append(plan.Steps, Step{ID: "hostname:" + hostname, Phase: "configuration", Hostname: hostname})
	}
	if initErr == nil {
		switch init {
		case "systemd":
			for _, service := range profile.Services {
				plan.Steps = append(plan.Steps, Step{ID: "service:" + service, Phase: "init", Service: service})
			}
			if profile.DefaultTarget != "" {
				plan.Steps = append(plan.Steps, Step{ID: "default-target:" + profile.DefaultTarget, Phase: "init", DefaultTarget: profile.DefaultTarget})
			}
		case "openrc":
			for _, service := range profile.Services {
				// Systemd ".service" units in shared profiles are skipped on OpenRC;
				// explicit OpenRC init script names (e.g. "chronyd", "lightdm") are managed via rc-update.
				if strings.HasSuffix(service, ".service") {
					continue
				}
				plan.Steps = append(plan.Steps, Step{ID: "service:" + service, Phase: "init", Service: service})
			}
		}
	}
	if len(recipe.sysroots) > 0 {
		for idx, source := range recipe.sysroots {
			stepID := fmt.Sprintf("sysroot:copy:%d", idx+1)
			if err := plan.addSysrootStep(stepID, source, true); err != nil {
				return plan, err
			}
		}
	} else if recipe.Sysroot != "" {
		source := recipe.Sysroot
		if !filepath.IsAbs(source) {
			if recipe.baseDir == "" {
				return plan, fmt.Errorf("relative sysroot requires loading the recipe from a file")
			}
			source = filepath.Join(recipe.baseDir, source)
		}
		if err := plan.AddSysroot(source); err != nil {
			return plan, err
		}
	}
	return plan, nil
}

func isSystemdSpecificPackage(pkg string) bool {
	return pkg == "systemd" || strings.HasPrefix(pkg, "systemd-")
}

// parsePackageSpec parses a single package name or a pipe-separated ordered list
// of alternative package names (e.g. "wget2-wget | wget"). Every candidate must
// match the strict package identifier regex.
func parsePackageSpec(raw string) ([]string, string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, "", fmt.Errorf("invalid package or service name %q", raw)
	}
	parts := strings.Split(raw, "|")
	candidates := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		cand := strings.TrimSpace(part)
		if cand == "" || !identifier.MatchString(cand) {
			return nil, "", fmt.Errorf("invalid package or service name %q", raw)
		}
		if !seen[cand] {
			seen[cand] = true
			candidates = append(candidates, cand)
		}
	}
	return candidates, strings.Join(candidates, " | "), nil
}

func normalizePackageSpec(raw string) string {
	if _, canonical, err := parsePackageSpec(raw); err == nil {
		return canonical
	}
	return raw
}
