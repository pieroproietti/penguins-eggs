package chef

import (
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"penguins-eggs/src/sys"
)

const (
	ChefSystemRecipesDir  = "/etc/penguins-chef/recipes"
	SystemRecipesDir      = "/etc/penguins-eggs.d/recipes"
	ChefSharedRecipesDir  = "/usr/share/penguins-chef/recipes"
	SharedRecipesDir      = "/usr/share/penguins-eggs/recipes"
	DefaultRemoteRepo     = "https://github.com/pieroproietti/penguins-chef.git"
)

var knownTargetProfileKeys = map[string]bool{
	"apt":                 true,
	"pacman":              true,
	"dnf":                 true,
	"zypper":              true,
	"apk":                 true,
	"debian":              true,
	"ubuntu":              true,
	"devuan":              true,
	"openkylin":           true,
	"linuxmint":           true,
	"arch":                true,
	"archlinux":           true,
	"manjaro":             true,
	"garuda":              true,
	"cachyos":             true,
	"fedora":              true,
	"rhel":                true,
	"rocky":               true,
	"almalinux":           true,
	"opensuse":            true,
	"opensuse-tumbleweed": true,
	"opensuse-leap":       true,
	"suse":                true,
	"alpine":              true,
}

// DefaultSearchDirs restituisce l'elenco ordinato delle directory di ricerca ricette:
// dispensa locale (.chef/recipes), dispensa utente (~/.chef/recipes),
// directory di sistema (/etc/penguins-chef/recipes e /etc/penguins-eggs.d/recipes)
// e directory condivise (/usr/share/penguins-chef/recipes e /usr/share/penguins-eggs/recipes).
func DefaultSearchDirs() []string {
	var dirs []string
	seen := make(map[string]bool)
	add := func(d string) {
		if d == "" {
			return
		}
		clean := filepath.Clean(d)
		if !seen[clean] {
			seen[clean] = true
			dirs = append(dirs, clean)
		}
	}

	if cwd, err := os.Getwd(); err == nil {
		add(filepath.Join(cwd, ".chef", "recipes"))
	}
	if sudoUser := strings.TrimSpace(os.Getenv("SUDO_USER")); sudoUser != "" && sudoUser != "root" {
		add(filepath.Join("/home", sudoUser, ".chef", "recipes"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, ".chef", "recipes"))
	}
	add(ChefSystemRecipesDir)
	add(SystemRecipesDir)
	add(ChefSharedRecipesDir)
	add(SharedRecipesDir)
	return dirs
}

// DefaultSyncDestDir restituisce la destinazione predefinita per lo scaricamento ricette remote.
func DefaultSyncDestDir() string {
	if os.Geteuid() == 0 {
		return ChefSystemRecipesDir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".chef", "recipes")
	}
	return ChefSystemRecipesDir
}

// ParseRecipe analizza il contenuto YAML di una singola ricetta (senza espandere gli include) e ne valida la sintassi.
func ParseRecipe(data []byte, sourcePath string) (*Recipe, error) {
	doc, err := parseYAMLDocument(string(data))
	if err != nil {
		return nil, err
	}
	if doc == nil || doc.kind == yamlNull {
		return nil, fmt.Errorf("ricetta YAML vuota")
	}
	if doc.kind != yamlMap {
		return nil, fmt.Errorf("riga %d: la radice della ricetta deve essere una mappa YAML", doc.line)
	}

	r := &Recipe{
		Version:    DefaultRecipeVersion,
		Variables:  make(map[string]string),
		SourcePath: sourcePath,
		Packages: PackagesSpec{
			ByTarget:       make(map[string][]string),
			RemoveByTarget: make(map[string][]string),
		},
	}

	baseDir := ""
	if sourcePath != "" && !isRemoteHTTPURL(sourcePath) {
		baseDir = filepath.Dir(sourcePath)
	}

	hasExplicitVersion := false

	for _, entry := range doc.entries {
		key := strings.ToLower(strings.TrimSpace(entry.key))
		val := entry.val

		switch key {
		case "version":
			hasExplicitVersion = true
			s, err := val.asString()
			if err != nil {
				return nil, fmt.Errorf("campo 'version': %w", err)
			}
			v, convErr := strconv.Atoi(strings.TrimSpace(s))
			if convErr != nil {
				return nil, fmt.Errorf("campo 'version' non numerico: %q", s)
			}
			r.Version = v

		case "name":
			s, err := val.asString()
			if err != nil {
				return nil, fmt.Errorf("campo 'name': %w", err)
			}
			r.Name = strings.TrimSpace(s)

		case "description", "summary":
			s, err := val.asString()
			if err != nil {
				return nil, fmt.Errorf("campo '%s': %w", key, err)
			}
			r.Description = strings.TrimSpace(s)

		case "category":
			s, err := val.asString()
			if err != nil {
				return nil, fmt.Errorf("campo 'category': %w", err)
			}
			r.Category = strings.TrimSpace(s)

		case "author", "maintainer":
			s, err := val.asString()
			if err != nil {
				return nil, fmt.Errorf("campo '%s': %w", key, err)
			}
			r.Author = strings.TrimSpace(s)

		case "tags":
			list, err := val.asStringSlice()
			if err != nil {
				return nil, fmt.Errorf("campo 'tags': %w", err)
			}
			r.Tags = append(r.Tags, list...)

		case "distros", "supported_distros":
			list, err := val.asStringSlice()
			if err != nil {
				return nil, fmt.Errorf("campo '%s': %w", key, err)
			}
			r.Distros = append(r.Distros, list...)

		case "include", "includes":
			list, err := val.asStringSlice()
			if err != nil {
				return nil, fmt.Errorf("campo '%s': %w", key, err)
			}
			r.Includes = append(r.Includes, list...)

		case "variables", "vars":
			if val.kind != yamlNull {
				if val.kind != yamlMap {
					return nil, fmt.Errorf("riga %d: '%s' deve essere una mappa chiave: valore", val.line, key)
				}
				for _, ve := range val.entries {
					vs, err := ve.val.asString()
					if err != nil {
						return nil, fmt.Errorf("variabile %q: %w", ve.key, err)
					}
					r.Variables[strings.TrimSpace(ve.key)] = vs
				}
			}

		case "packages":
			if err := parsePackagesNode(val, &r.Packages); err != nil {
				return nil, err
			}

		case "packages_remove", "remove_packages":
			list, err := val.asStringSlice()
			if err != nil {
				return nil, fmt.Errorf("campo '%s': %w", key, err)
			}
			r.Packages.Remove = append(r.Packages.Remove, list...)

		case "sysroot", "overlay":
			s, err := val.asString()
			if err != nil {
				return nil, fmt.Errorf("campo '%s': %w", key, err)
			}
			s = strings.TrimSpace(s)
			if s != "" {
				if hasDotDotSegment(s) {
					return nil, fmt.Errorf("sysroot %q: path traversal '..' non consentito", s)
				}
				if baseDir != "" && !filepath.IsAbs(s) {
					s = filepath.Join(baseDir, s)
				}
				r.Sysroot = s
			}

		case "files", "configuration":
			steps, err := parseFilesNode(val, baseDir)
			if err != nil {
				return nil, fmt.Errorf("sezione '%s': %w", key, err)
			}
			r.Files = append(r.Files, steps...)

		case "users":
			users, err := parseUsersNode(val)
			if err != nil {
				return nil, fmt.Errorf("sezione 'users': %w", err)
			}
			r.Users = append(r.Users, users...)

		case "commands", "scripts":
			cmds, err := parseCommandsNode(val)
			if err != nil {
				return nil, fmt.Errorf("sezione '%s': %w", key, err)
			}
			r.Commands = append(r.Commands, cmds...)

		case "services":
			svcs, err := parseServicesNode(val)
			if err != nil {
				return nil, fmt.Errorf("sezione 'services': %w", err)
			}
			r.Services = append(r.Services, svcs...)

		case "post_install", "postinstall", "hooks":
			cmds, err := parseCommandsNode(val)
			if err != nil {
				return nil, fmt.Errorf("sezione '%s': %w", key, err)
			}
			r.PostInstall = append(r.PostInstall, cmds...)

		default:
			if knownTargetProfileKeys[key] {
				if err := parseDistroProfileBlock(NormalizeTargetKey(key), val, &r.Packages); err != nil {
					return nil, fmt.Errorf("blocco profilo '%s': %w", key, err)
				}
			}
		}
	}

	if !hasExplicitVersion {
		r.Version = DefaultRecipeVersion
	}

	if r.Name == "" && sourcePath != "" {
		stem := recipeFileStem(sourcePath)
		if (stem == "recipe" || stem == "index") && baseDir != "" {
			stem = filepath.Base(baseDir)
		}
		r.Name = stem
	}

	// Convenzione bundle penguins-chef: <categoria>/<nome>/<nome>.yaml + <categoria>/<nome>/sysroot/
	if r.Sysroot == "" && baseDir != "" && sourcePath != "" {
		stem := recipeFileStem(sourcePath)
		if filepath.Base(baseDir) == stem || stem == "recipe" {
			candSysroot := filepath.Join(baseDir, "sysroot")
			if st, err := os.Stat(candSysroot); err == nil && st.IsDir() {
				r.Sysroot = candSysroot
			}
		}
	}
	if r.Sysroot != "" {
		r.Sysroots = []string{r.Sysroot}
	}

	if err := r.Validate(); err != nil {
		return nil, err
	}
	return r, nil
}

func parsePackagesNode(val *yamlNode, spec *PackagesSpec) error {
	if val == nil || val.kind == yamlNull {
		return nil
	}
	if val.kind == yamlSeq || val.kind == yamlScalar {
		list, err := val.asStringSlice()
		if err != nil {
			return fmt.Errorf("sezione 'packages': %w", err)
		}
		spec.Install = append(spec.Install, list...)
		return nil
	}
	if val.kind != yamlMap {
		return fmt.Errorf("riga %d: 'packages' deve essere una lista o una mappa", val.line)
	}
	for _, entry := range val.entries {
		subKey := strings.ToLower(strings.TrimSpace(entry.key))
		list, err := entry.val.asStringSlice()
		if err != nil {
			return fmt.Errorf("packages.%s: %w", subKey, err)
		}
		switch subKey {
		case "install", "common", "all":
			spec.Install = append(spec.Install, list...)
		case "remove", "purge":
			spec.Remove = append(spec.Remove, list...)
		default:
			nk := NormalizeTargetKey(subKey)
			spec.ByTarget[nk] = append(spec.ByTarget[nk], list...)
		}
	}
	return nil
}

func parseDistroProfileBlock(targetKey string, val *yamlNode, spec *PackagesSpec) error {
	if val == nil || val.kind == yamlNull {
		return nil
	}
	if val.kind == yamlSeq {
		list, err := val.asStringSlice()
		if err != nil {
			return err
		}
		spec.ByTarget[targetKey] = append(spec.ByTarget[targetKey], list...)
		return nil
	}
	if val.kind != yamlMap {
		return fmt.Errorf("riga %d: attesa mappa o lista per profilo %q", val.line, targetKey)
	}
	for _, e := range val.entries {
		k := strings.ToLower(strings.TrimSpace(e.key))
		switch k {
		case "packages", "install":
			list, err := e.val.asStringSlice()
			if err != nil {
				return err
			}
			spec.ByTarget[targetKey] = append(spec.ByTarget[targetKey], list...)
		case "remove", "packages_remove", "remove_packages":
			list, err := e.val.asStringSlice()
			if err != nil {
				return err
			}
			spec.RemoveByTarget[targetKey] = append(spec.RemoveByTarget[targetKey], list...)
		}
	}
	return nil
}

func parseFilesNode(val *yamlNode, baseDir string) ([]FileStep, error) {
	if val == nil || val.kind == yamlNull {
		return nil, nil
	}
	if val.kind != yamlSeq {
		return nil, fmt.Errorf("riga %d: attesa lista di file", val.line)
	}
	var out []FileStep
	for _, item := range val.items {
		if item.kind != yamlMap {
			return nil, fmt.Errorf("riga %d: ogni elemento file deve essere una mappa", item.line)
		}
		var step FileStep
		for _, e := range item.entries {
			k := strings.ToLower(strings.TrimSpace(e.key))
			s, err := e.val.asString()
			if err != nil {
				return nil, fmt.Errorf("campo '%s': %w", k, err)
			}
			switch k {
			case "path", "file", "dest", "target":
				step.Path = strings.TrimSpace(s)
			case "content":
				step.Content = s
			case "source", "src":
				src := strings.TrimSpace(s)
				if src != "" {
					if hasDotDotSegment(src) {
						return nil, fmt.Errorf("file source %q: path traversal '..' non consentito", src)
					}
					if baseDir != "" && !filepath.IsAbs(src) {
						src = filepath.Join(baseDir, src)
					}
				}
				step.Source = src
			case "mode", "permissions", "perm":
				step.Mode = strings.TrimSpace(s)
			case "owner":
				step.Owner = strings.TrimSpace(s)
			case "append":
				b, convErr := strconv.ParseBool(strings.TrimSpace(s))
				if convErr != nil {
					return nil, fmt.Errorf("riga %d: valore booleano non valido per 'append': %q", e.val.line, s)
				}
				step.Append = b
			}
		}
		out = append(out, step)
	}
	return out, nil
}

func parseUsersNode(val *yamlNode) ([]UserStep, error) {
	if val == nil || val.kind == yamlNull {
		return nil, nil
	}
	if val.kind != yamlSeq {
		return nil, fmt.Errorf("riga %d: attesa lista di utenti", val.line)
	}
	var out []UserStep
	for _, item := range val.items {
		if item.kind == yamlScalar {
			out = append(out, UserStep{
				Name:       strings.TrimSpace(item.scalar),
				CreateHome: true,
			})
			continue
		}
		if item.kind != yamlMap {
			return nil, fmt.Errorf("riga %d: elemento utente non valido", item.line)
		}
		u := UserStep{CreateHome: true}
		explicitCreateHome := false
		for _, e := range item.entries {
			k := strings.ToLower(strings.TrimSpace(e.key))
			switch k {
			case "name", "username", "user":
				s, err := e.val.asString()
				if err != nil {
					return nil, err
				}
				u.Name = strings.TrimSpace(s)
			case "password", "pass":
				s, err := e.val.asString()
				if err != nil {
					return nil, err
				}
				u.Password = s
			case "uid":
				s, err := e.val.asString()
				if err != nil {
					return nil, err
				}
				uid, convErr := strconv.Atoi(strings.TrimSpace(s))
				if convErr != nil {
					return nil, fmt.Errorf("riga %d: UID non numerico %q", e.val.line, s)
				}
				u.UID = uid
			case "shell":
				s, err := e.val.asString()
				if err != nil {
					return nil, err
				}
				u.Shell = strings.TrimSpace(s)
			case "groups":
				if e.val.kind == yamlScalar && strings.Contains(e.val.scalar, ",") {
					for _, g := range strings.Split(e.val.scalar, ",") {
						if gt := strings.TrimSpace(g); gt != "" {
							u.Groups = append(u.Groups, gt)
						}
					}
				} else {
					list, err := e.val.asStringSlice()
					if err != nil {
						return nil, err
					}
					u.Groups = append(u.Groups, list...)
				}
			case "create_home", "createhome":
				s, err := e.val.asString()
				if err != nil {
					return nil, err
				}
				b, convErr := strconv.ParseBool(strings.TrimSpace(s))
				if convErr != nil {
					return nil, fmt.Errorf("riga %d: valore booleano non valido per 'create_home': %q", e.val.line, s)
				}
				u.CreateHome = b
				explicitCreateHome = true
			case "system":
				s, err := e.val.asString()
				if err != nil {
					return nil, err
				}
				b, convErr := strconv.ParseBool(strings.TrimSpace(s))
				if convErr != nil {
					return nil, fmt.Errorf("riga %d: valore booleano non valido per 'system': %q", e.val.line, s)
				}
				u.System = b
			}
		}
		if u.System && !explicitCreateHome {
			u.CreateHome = false
		}
		out = append(out, u)
	}
	return out, nil
}

func parseCommandsNode(val *yamlNode) ([]CommandStep, error) {
	if val == nil || val.kind == yamlNull {
		return nil, nil
	}
	if val.kind != yamlSeq {
		return nil, fmt.Errorf("riga %d: attesa lista di comandi", val.line)
	}
	var out []CommandStep
	for _, item := range val.items {
		if item.kind == yamlScalar {
			out = append(out, CommandStep{Run: strings.TrimSpace(item.scalar)})
			continue
		}
		if item.kind != yamlMap {
			return nil, fmt.Errorf("riga %d: elemento comando non valido", item.line)
		}
		var step CommandStep
		for _, e := range item.entries {
			k := strings.ToLower(strings.TrimSpace(e.key))
			s, err := e.val.asString()
			if err != nil {
				return nil, err
			}
			switch k {
			case "name", "description":
				step.Name = strings.TrimSpace(s)
			case "run", "cmd", "command":
				step.Run = strings.TrimSpace(s)
			case "creates":
				step.Creates = strings.TrimSpace(s)
			case "unless":
				step.Unless = strings.TrimSpace(s)
			}
		}
		out = append(out, step)
	}
	return out, nil
}

func parseServicesNode(val *yamlNode) ([]ServiceStep, error) {
	if val == nil || val.kind == yamlNull {
		return nil, nil
	}
	if val.kind != yamlSeq {
		return nil, fmt.Errorf("riga %d: attesa lista di servizi", val.line)
	}
	var out []ServiceStep
	for _, item := range val.items {
		if item.kind == yamlScalar {
			out = append(out, ServiceStep{
				Name:   strings.TrimSpace(item.scalar),
				Action: ServiceEnable,
			})
			continue
		}
		if item.kind != yamlMap {
			return nil, fmt.Errorf("riga %d: elemento servizio non valido", item.line)
		}
		svc := ServiceStep{Action: ServiceEnable}
		for _, e := range item.entries {
			k := strings.ToLower(strings.TrimSpace(e.key))
			s, err := e.val.asString()
			if err != nil {
				return nil, err
			}
			switch k {
			case "name", "service", "unit":
				svc.Name = strings.TrimSpace(s)
			case "action", "state":
				act := strings.ToLower(strings.TrimSpace(s))
				switch act {
				case "enabled":
					act = "enable"
				case "disabled":
					act = "disable"
				case "started":
					act = "start"
				case "stopped":
					act = "stop"
				case "masked":
					act = "mask"
				}
				svc.Action = ServiceAction(act)
			}
		}
		out = append(out, svc)
	}
	return out, nil
}

// LoadRecipe carica una ricetta risolvendo path locali, nomi nella dispensa di sistema/utente,
// URL HTTP(S) o repository Git remoti, espandendo ricorsivamente le direttive 'include'.
func LoadRecipe(ref string, searchDirs ...string) (*Recipe, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, fmt.Errorf("nome o percorso ricetta vuoto")
	}
	dirs := effectiveSearchDirs(searchDirs)

	// 1. Repository Git remoto (es. git+https://github.com/.../repo.git#recipes/dev/devel.yaml)
	if isGitRecipeRef(ref) {
		return loadFromGitRef(ref, dirs)
	}

	// 2. URL HTTP/HTTPS diretto a un file YAML
	if isRemoteHTTPURL(ref) {
		raw, err := fetchHTTPBytes(ref)
		if err != nil {
			return nil, err
		}
		r, err := ParseRecipe(raw, ref)
		if err != nil {
			return nil, err
		}
		if len(r.Includes) > 0 {
			return expandRecipeIncludes(r, dirs, map[string]bool{ref: true})
		}
		return r, nil
	}

	resolvedPath, err := ResolveRecipePath(ref, dirs...)
	if err != nil {
		return nil, err
	}
	return loadLocalWithIncludes(resolvedPath, dirs, make(map[string]bool))
}

func loadLocalWithIncludes(absOrRelPath string, searchDirs []string, stack map[string]bool) (*Recipe, error) {
	absPath, err := filepath.Abs(absOrRelPath)
	if err != nil {
		absPath = filepath.Clean(absOrRelPath)
	}
	if stack[absPath] {
		return nil, fmt.Errorf("dipendenza circolare rilevata negli include della ricetta: %s", absPath)
	}
	stack[absPath] = true
	defer delete(stack, absPath)

	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil, fmt.Errorf("lettura ricetta %s: %w", absPath, err)
	}
	r, err := ParseRecipe(raw, absPath)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", absPath, err)
	}
	if len(r.Includes) == 0 {
		return r, nil
	}
	return expandRecipeIncludes(r, searchDirs, stack)
}

func expandRecipeIncludes(mainRecipe *Recipe, searchDirs []string, stack map[string]bool) (*Recipe, error) {
	merged := &Recipe{
		Version:     mainRecipe.Version,
		Name:        mainRecipe.Name,
		Description: mainRecipe.Description,
		Category:    mainRecipe.Category,
		Author:      mainRecipe.Author,
		Tags:        append([]string(nil), mainRecipe.Tags...),
		Distros:     append([]string(nil), mainRecipe.Distros...),
		Includes:    append([]string(nil), mainRecipe.Includes...),
		Variables:   make(map[string]string),
		Packages: PackagesSpec{
			ByTarget:       make(map[string][]string),
			RemoveByTarget: make(map[string][]string),
		},
		Sysroot:    mainRecipe.Sysroot,
		SourcePath: mainRecipe.SourcePath,
	}

	localDirs := searchDirs
	if mainRecipe.SourcePath != "" && !isRemoteHTTPURL(mainRecipe.SourcePath) {
		recipeDir := filepath.Dir(mainRecipe.SourcePath)
		localDirs = append([]string{recipeDir, filepath.Dir(recipeDir)}, searchDirs...)
	}

	for _, inc := range mainRecipe.Includes {
		var incRecipe *Recipe
		var err error
		if isRemoteHTTPURL(inc) {
			raw, fErr := fetchHTTPBytes(inc)
			if fErr != nil {
				return nil, fmt.Errorf("include remoto %q: %w", inc, fErr)
			}
			if stack[inc] {
				return nil, fmt.Errorf("dipendenza circolare su include remoto: %s", inc)
			}
			stack[inc] = true
			incRecipe, err = ParseRecipe(raw, inc)
			if err == nil && len(incRecipe.Includes) > 0 {
				incRecipe, err = expandRecipeIncludes(incRecipe, localDirs, stack)
			}
			delete(stack, inc)
		} else {
			incPath, rErr := ResolveRecipePath(inc, localDirs...)
			if rErr != nil {
				return nil, fmt.Errorf("include %q in %s: %w", inc, mainRecipe.Name, rErr)
			}
			incRecipe, err = loadLocalWithIncludes(incPath, searchDirs, stack)
		}
		if err != nil {
			return nil, err
		}
		mergeIntoRecipe(merged, incRecipe)
	}

	// Applica infine i contenuti della ricetta principale (che sovrascrivono variabili o estendono gli step)
	mergeIntoRecipe(merged, mainRecipe)

	if err := merged.Validate(); err != nil {
		return nil, err
	}
	return merged, nil
}

func mergeIntoRecipe(dst, src *Recipe) {
	for k, v := range src.Variables {
		dst.Variables[k] = v
	}
	dst.Packages.Install = appendUniqueStrings(dst.Packages.Install, src.Packages.Install...)
	dst.Packages.Remove = appendUniqueStrings(dst.Packages.Remove, src.Packages.Remove...)
	for k, list := range src.Packages.ByTarget {
		dst.Packages.ByTarget[k] = appendUniqueStrings(dst.Packages.ByTarget[k], list...)
	}
	for k, list := range src.Packages.RemoveByTarget {
		dst.Packages.RemoveByTarget[k] = appendUniqueStrings(dst.Packages.RemoveByTarget[k], list...)
	}
	for _, sr := range src.OverlayDirs() {
		dst.Sysroots = appendUniqueStrings(dst.Sysroots, sr)
	}
	if src.Sysroot != "" {
		dst.Sysroot = src.Sysroot
	}
	dst.Files = append(dst.Files, src.Files...)
	dst.Users = append(dst.Users, src.Users...)
	dst.Commands = append(dst.Commands, src.Commands...)
	dst.Services = append(dst.Services, src.Services...)
	dst.PostInstall = append(dst.PostInstall, src.PostInstall...)
}

// ResolveRecipePath risolve un riferimento locale o simbolico (es. "colibri", "costumes/colibri", "/path/foo.yaml")
// nel percorso effettivo del file YAML su disco.
func ResolveRecipePath(ref string, searchDirs ...string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", fmt.Errorf("riferimento ricetta vuoto")
	}

	// 1. Percorso diretto a file o directory locale
	if st, err := os.Stat(ref); err == nil {
		if !st.IsDir() {
			return filepath.Clean(ref), nil
		}
		if found := findRecipeInBundleDir(ref); found != "" {
			return found, nil
		}
	}

	dirs := effectiveSearchDirs(searchDirs)
	base := filepath.Base(ref)
	hasExt := strings.HasSuffix(strings.ToLower(ref), ".yaml") || strings.HasSuffix(strings.ToLower(ref), ".yml")

	// 2. Ricerca per percorso relativo nelle directory della dispensa
	for _, dir := range dirs {
		var candidates []string
		if hasExt {
			candidates = append(candidates, filepath.Join(dir, ref))
		} else {
			candidates = append(candidates,
				filepath.Join(dir, ref+".yaml"),
				filepath.Join(dir, ref+".yml"),
				filepath.Join(dir, ref, base+".yaml"),
				filepath.Join(dir, ref, base+".yml"),
				filepath.Join(dir, ref, "recipe.yaml"),
				filepath.Join(dir, ref, "recipe.yml"),
			)
		}
		for _, c := range candidates {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return filepath.Clean(c), nil
			}
		}
	}

	// 3. Fallback: ricerca per nome ricetta o ID foglia tra tutte le ricette indicizzate
	if !strings.Contains(ref, "/") && !hasExt {
		items, _ := ListRecipes(dirs...)
		for _, item := range items {
			if strings.EqualFold(item.Name, ref) || strings.EqualFold(filepath.Base(item.ID), ref) {
				return item.Path, nil
			}
		}
	}

	return "", fmt.Errorf("ricetta %q non trovata (cercata in: %s)", ref, strings.Join(dirs, ", "))
}

// ListRecipes scansiona le directory specificate (o DefaultSearchDirs) ed elenca tutte le ricette YAML valide.
func ListRecipes(searchDirs ...string) ([]RecipeInfo, error) {
	dirs := effectiveSearchDirs(searchDirs)
	var results []RecipeInfo
	seenPaths := make(map[string]bool)
	seenIDs := make(map[string]bool)

	for _, rootDir := range dirs {
		info, err := os.Stat(rootDir)
		if err != nil || !info.IsDir() {
			continue
		}

		walkErr := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, wErr error) error {
			if wErr != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if path != rootDir && (strings.HasPrefix(name, ".") || name == "sysroot" || name == "overlay" || name == "files" || name == "assets") {
					return filepath.SkipDir
				}
				return nil
			}
			lower := strings.ToLower(d.Name())
			if !strings.HasSuffix(lower, ".yaml") && !strings.HasSuffix(lower, ".yml") {
				return nil
			}

			absPath, aErr := filepath.Abs(path)
			if aErr != nil {
				absPath = filepath.Clean(path)
			}
			if seenPaths[absPath] {
				return nil
			}
			seenPaths[absPath] = true

			raw, rErr := os.ReadFile(path)
			if rErr != nil {
				return nil
			}
			rec, pErr := ParseRecipe(raw, path)
			if pErr != nil {
				return nil
			}

			id := computeRecipeID(rootDir, path)
			if seenIDs[id] {
				return nil
			}
			seenIDs[id] = true

			cat := rec.Category
			if cat == "" && strings.Contains(id, "/") {
				cat = strings.SplitN(id, "/", 2)[0]
			}

			results = append(results, RecipeInfo{
				ID:          id,
				Name:        rec.Name,
				Category:    cat,
				Description: rec.Description,
				Path:        filepath.Clean(path),
				Version:     rec.Version,
			})
			return nil
		})
		if walkErr != nil {
			return nil, walkErr
		}
	}

	sort.Slice(results, func(i, j int) bool {
		if results[i].ID != results[j].ID {
			return results[i].ID < results[j].ID
		}
		return results[i].Path < results[j].Path
	})
	return results, nil
}

// SyncRemoteRecipes clona o aggiorna un repository Git di ricette (es. pieroproietti/penguins-chef)
// copiando le ricette nella directory locale destDir.
func SyncRemoteRecipes(repoURL, destDir string, out io.Writer) error {
	if strings.TrimSpace(repoURL) == "" {
		repoURL = DefaultRemoteRepo
	}
	if strings.TrimSpace(destDir) == "" {
		destDir = DefaultSyncDestDir()
	}

	tmpClone, err := os.MkdirTemp("", "eggs-chef-git-*")
	if err != nil {
		return fmt.Errorf("creazione directory temporanea git: %w", err)
	}
	defer os.RemoveAll(tmpClone)

	if out != nil {
		fmt.Fprintf(out, "==> Scaricamento ricette da %s...\n", repoURL)
	}
	if err := sys.RunCmd("/", "git", "clone", "--depth", "1", repoURL, tmpClone); err != nil {
		return fmt.Errorf("git clone %s fallito: %w", repoURL, err)
	}

	srcRecipes := tmpClone
	if st, err := os.Stat(filepath.Join(tmpClone, "recipes")); err == nil && st.IsDir() {
		srcRecipes = filepath.Join(tmpClone, "recipes")
	} else {
		_ = os.RemoveAll(filepath.Join(tmpClone, ".git"))
	}

	if err := os.MkdirAll(destDir, 0755); err != nil {
		return fmt.Errorf("creazione directory ricette %s: %w", destDir, err)
	}
	if err := sys.CopyTreePreserving(srcRecipes, destDir); err != nil {
		return fmt.Errorf("sincronizzazione ricette in %s: %w", destDir, err)
	}
	if out != nil {
		fmt.Fprintf(out, "==> Ricette aggiornate in %s\n", destDir)
	}
	return nil
}

func loadFromGitRef(ref string, searchDirs []string) (*Recipe, error) {
	cleaned := strings.TrimPrefix(ref, "git+")
	repoURL, subPath, _ := strings.Cut(cleaned, "#")
	if strings.TrimSpace(repoURL) == "" {
		return nil, fmt.Errorf("URL repository git non valido: %q", ref)
	}

	tmpDir, err := os.MkdirTemp("", "eggs-chef-repo-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	if err := sys.RunCmd("/", "git", "clone", "--depth", "1", repoURL, tmpDir); err != nil {
		return nil, fmt.Errorf("git clone %s: %w", repoURL, err)
	}

	searchRoots := []string{tmpDir}
	if st, err := os.Stat(filepath.Join(tmpDir, "recipes")); err == nil && st.IsDir() {
		searchRoots = append([]string{filepath.Join(tmpDir, "recipes")}, searchRoots...)
	}
	allDirs := append(searchRoots, searchDirs...)

	target := strings.TrimSpace(subPath)
	if target == "" {
		target = tmpDir
	}
	resolved, err := ResolveRecipePath(target, allDirs...)
	if err != nil {
		return nil, err
	}
	return loadLocalWithIncludes(resolved, allDirs, make(map[string]bool))
}

func fetchHTTPBytes(url string) ([]byte, error) {
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, fmt.Errorf("download ricetta %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("download ricetta %s: HTTP %d", url, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("lettura risposta %s: %w", url, err)
	}
	return data, nil
}

func isRemoteHTTPURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func isGitRecipeRef(s string) bool {
	if strings.HasPrefix(s, "git+") || strings.HasPrefix(s, "git://") || strings.HasPrefix(s, "git@") {
		return true
	}
	base, _, hasFrag := strings.Cut(s, "#")
	if strings.HasSuffix(base, ".git") {
		return true
	}
	if isRemoteHTTPURL(s) && hasFrag {
		return true
	}
	return false
}

func effectiveSearchDirs(dirs []string) []string {
	var out []string
	for _, d := range dirs {
		if t := strings.TrimSpace(d); t != "" {
			out = append(out, filepath.Clean(t))
		}
	}
	if len(out) == 0 {
		return DefaultSearchDirs()
	}
	return out
}

func findRecipeInBundleDir(dir string) string {
	base := filepath.Base(filepath.Clean(dir))
	for _, cand := range []string{
		filepath.Join(dir, base+".yaml"),
		filepath.Join(dir, base+".yml"),
		filepath.Join(dir, "recipe.yaml"),
		filepath.Join(dir, "recipe.yml"),
	} {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return filepath.Clean(cand)
		}
	}
	return ""
}

func computeRecipeID(rootDir, filePath string) string {
	rel, err := filepath.Rel(rootDir, filePath)
	if err != nil {
		return recipeFileStem(filePath)
	}
	rel = filepath.ToSlash(rel)
	ext := filepath.Ext(rel)
	noExt := strings.TrimSuffix(rel, ext)

	// Se è un bundle <cat>/<nome>/<nome>.yaml o <cat>/<nome>/recipe.yaml -> ID = <cat>/<nome>
	dir := filepath.ToSlash(filepath.Dir(noExt))
	base := filepath.Base(noExt)
	if dir != "." && (filepath.Base(dir) == base || base == "recipe") {
		return dir
	}
	return noExt
}

func recipeFileStem(p string) string {
	base := filepath.Base(p)
	ext := filepath.Ext(base)
	return strings.TrimSuffix(base, ext)
}

func appendUniqueStrings(dst []string, items ...string) []string {
	seen := make(map[string]bool, len(dst))
	for _, existing := range dst {
		seen[existing] = true
	}
	for _, it := range items {
		t := strings.TrimSpace(it)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		dst = append(dst, t)
	}
	return dst
}
