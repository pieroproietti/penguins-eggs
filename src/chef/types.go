package chef

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const DefaultRecipeVersion = 1

var validUsernameRe = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// ServiceAction rappresenta l'operazione dichiarativa su un servizio di sistema.
type ServiceAction string

const (
	ServiceEnable  ServiceAction = "enable"
	ServiceDisable ServiceAction = "disable"
	ServiceStart   ServiceAction = "start"
	ServiceStop    ServiceAction = "stop"
	ServiceMask    ServiceAction = "mask"
)

// Recipe modella una ricetta YAML completa in stile penguins-chef (version: 1).
type Recipe struct {
	Version     int               `json:"version"`                // Versione dello schema ricetta (1)
	Name        string            `json:"name"`                   // Identificativo della ricetta
	Description string            `json:"description,omitempty"`  // Descrizione leggibile della ricetta
	Category    string            `json:"category,omitempty"`     // Categoria funzionale (es. "costumes", "development", "multimedia")
	Author      string            `json:"author,omitempty"`       // Autore opzionale
	Tags        []string          `json:"tags,omitempty"`         // Tag opzionali di ricerca
	Distros     []string          `json:"distros,omitempty"`      // Restrizione opzionale alle sole distro/famiglie elencate
	Includes    []string          `json:"includes,omitempty"`     // Ricette base incluse (composizione modulare DRY)
	Variables   map[string]string `json:"variables,omitempty"`    // Variabili espandibili negli step (${VAR} o {{VAR}})
	Packages    PackagesSpec      `json:"packages"`               // Pacchetti da installare o rimuovere (comuni e per distro/PM)
	Sysroot     string            `json:"sysroot,omitempty"`      // Directory overlay opzionale (es. "sysroot") copiata su rootDir
	Sysroots    []string          `json:"sysroots,omitempty"`     // Catena completa di directory overlay risolte (include + ricetta corrente)
	Files       []FileStep        `json:"files,omitempty"`        // File di configurazione o asset singoli da scrivere/aggiornare
	Users       []UserStep        `json:"users,omitempty"`        // Utenti di sistema o desktop da creare/configurare
	Commands    []CommandStep     `json:"commands,omitempty"`     // Comandi shell eseguiti in sequenza
	Services    []ServiceStep     `json:"services,omitempty"`     // Servizi di sistema (systemd, OpenRC, SysVinit)
	PostInstall []CommandStep     `json:"post_install,omitempty"` // Hook finali eseguiti al termine di tutti gli altri step
	SourcePath  string            `json:"source_path,omitempty"`  // Percorso sorgente risolto del file YAML
}

// PackagesSpec raccoglie i pacchetti comuni e quelli specifici per distribuzione o package manager.
type PackagesSpec struct {
	Install        []string            `json:"install,omitempty"`
	Remove         []string            `json:"remove,omitempty"`
	ByTarget       map[string][]string `json:"by_target,omitempty"`
	RemoveByTarget map[string][]string `json:"remove_by_target,omitempty"`
}

// FileStep descrive la creazione, copia o modifica idempotente di un file in rootDir.
type FileStep struct {
	Path    string `json:"path"`              // Percorso assoluto nel target (es. "/etc/sysctl.d/99-custom.conf")
	Content string `json:"content,omitempty"` // Contenuto inline (alternativo a Source)
	Source  string `json:"source,omitempty"`  // File sorgente relativo alla directory della ricetta (alternativo a Content)
	Mode    string `json:"mode,omitempty"`    // Permessi ottali opzionali (es. "0644", "0755")
	Owner   string `json:"owner,omitempty"`   // Proprietario opzionale "user:group" o "uid:gid"
	Append  bool   `json:"append,omitempty"`  // Se true, accoda Content in modo idempotente se non già presente
}

// UserStep descrive un account utente da creare o allineare in modo idempotente.
type UserStep struct {
	Name       string   `json:"name"`               // Username POSIX
	Password   string   `json:"password,omitempty"` // Password in chiaro (cifrata con $6$ SHA-512 in Go puro) o hash "$"
	UID        int      `json:"uid,omitempty"`      // UID esplicito opzionale (0 = assegnazione automatica)
	Shell      string   `json:"shell,omitempty"`    // Shell di login (default: /bin/bash o /bin/sh)
	Groups     []string `json:"groups,omitempty"`   // Gruppi supplementari (es. sudo, wheel, audio, video)
	CreateHome bool     `json:"create_home"`        // Crea e popola /home/<name> da /etc/skel
	System     bool     `json:"system,omitempty"`   // Account di sistema (UID < 1000)
}

// CommandStep descrive un comando shell con eventuali guardie di idempotenza.
type CommandStep struct {
	Name    string `json:"name,omitempty"`    // Descrizione opzionale dello step
	Run     string `json:"run"`               // Comando shell da eseguire tramite /bin/sh -e -c
	Creates string `json:"creates,omitempty"` // Percorso assoluto in rootDir: se esiste già, lo step viene saltato
	Unless  string `json:"unless,omitempty"`  // Comando di verifica: se termina con exit 0, lo step viene saltato
}

// ServiceStep descrive lo stato desiderato di un servizio del sistema di init.
type ServiceStep struct {
	Name   string        `json:"name"`   // Nome unità/servizio (es. "lightdm", "bluetooth")
	Action ServiceAction `json:"action"` // enable (default), disable, start, stop, mask
}

// RecipeInfo contiene i metadati sintetici usati da `chef list`.
type RecipeInfo struct {
	ID          string `json:"id"` // Identificativo relativo nella dispensa (es. "costumes/colibri")
	Name        string `json:"name"`
	Category    string `json:"category,omitempty"`
	Description string `json:"description,omitempty"`
	Path        string `json:"path"`
	Version     int    `json:"version"`
}

// StepStatus indica l'esito del singolo step durante l'esecuzione della ricetta.
type StepStatus string

const (
	StepExecuted StepStatus = "executed"
	StepSkipped  StepStatus = "skipped"
	StepDryRun   StepStatus = "dry-run"
)

// StepResult traccia un singolo passaggio elaborato dal motore Chef.
type StepResult struct {
	Kind   string     `json:"kind"`   // "packages", "users", "sysroot", "file", "command", "service", "post_install"
	Target string     `json:"target"` // Oggetto dello step
	Status StepStatus `json:"status"` // executed, skipped, dry-run
	Detail string     `json:"detail"` // Dettaglio sintetico
}

// CookReport riassume l'esecuzione completa (reale o dry-run) di una ricetta.
type CookReport struct {
	RecipeName string       `json:"recipe_name"`
	RootDir    string       `json:"root_dir"`
	DistroID   string       `json:"distro_id,omitempty"`
	PkgManager string       `json:"pkg_manager,omitempty"`
	DryRun     bool         `json:"dry_run"`
	Steps      []StepResult `json:"steps"`
}

// NormalizeTargetKey uniforma i nomi di distro e package manager usati nelle sezioni YAML.
func NormalizeTargetKey(raw string) string {
	k := strings.ToLower(strings.TrimSpace(raw))
	switch k {
	case "archlinux":
		return "arch"
	case "opensuse-tumbleweed", "opensuse-leap", "suse":
		return "opensuse"
	default:
		return k
	}
}

// ResolveInstall restituisce la lista deduplicata e deterministica dei pacchetti da installare
// combinando la lista comune con eventuali blocchi specifici per package manager, ID_LIKE e ID distro.
func (p PackagesSpec) ResolveInstall(distroID, distroLike, pkgMgrName string) []string {
	return resolveTargetedPackages(p.Install, p.ByTarget, distroID, distroLike, pkgMgrName)
}

// ResolveRemove restituisce la lista deduplicata dei pacchetti da rimuovere per il target attivo.
func (p PackagesSpec) ResolveRemove(distroID, distroLike, pkgMgrName string) []string {
	return resolveTargetedPackages(p.Remove, p.RemoveByTarget, distroID, distroLike, pkgMgrName)
}

func resolveTargetedPackages(base []string, byTarget map[string][]string, distroID, distroLike, pkgMgrName string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(items []string) {
		for _, item := range items {
			pkg := strings.TrimSpace(item)
			if pkg == "" || seen[pkg] {
				continue
			}
			seen[pkg] = true
			out = append(out, pkg)
		}
	}

	add(base)
	if len(byTarget) == 0 {
		return out
	}

	var keys []string
	if pm := NormalizeTargetKey(pkgMgrName); pm != "" {
		keys = append(keys, pm)
	}
	for _, tok := range strings.Fields(distroLike) {
		if nk := NormalizeTargetKey(tok); nk != "" {
			keys = append(keys, nk)
		}
	}
	if id := NormalizeTargetKey(distroID); id != "" {
		keys = append(keys, id)
	}

	visitedKeys := make(map[string]bool)
	for _, k := range keys {
		if visitedKeys[k] {
			continue
		}
		visitedKeys[k] = true
		add(byTarget[k])
		// Supporta alias archlinux <-> arch in lettura mappa
		if k == "arch" {
			add(byTarget["archlinux"])
		}
	}
	return out
}

// SupportsDistro verifica se la ricetta è compatibile con la distribuzione/package manager rilevati.
func (r *Recipe) SupportsDistro(distroID, distroLike, pkgMgrName string) bool {
	if len(r.Distros) == 0 {
		return true
	}
	active := map[string]bool{}
	if id := NormalizeTargetKey(distroID); id != "" {
		active[id] = true
	}
	for _, tok := range strings.Fields(distroLike) {
		if nk := NormalizeTargetKey(tok); nk != "" {
			active[nk] = true
		}
	}
	if pm := NormalizeTargetKey(pkgMgrName); pm != "" {
		active[pm] = true
	}
	for _, allowed := range r.Distros {
		if active[NormalizeTargetKey(allowed)] {
			return true
		}
	}
	return false
}

// Validate controlla la coerenza strutturale e di sicurezza della ricetta.
func (r *Recipe) Validate() error {
	if r == nil {
		return fmt.Errorf("ricetta nulla")
	}
	if r.Version == 0 {
		r.Version = DefaultRecipeVersion
	}
	if r.Version != DefaultRecipeVersion {
		return fmt.Errorf("versione ricetta non supportata: %d (attesa: %d)", r.Version, DefaultRecipeVersion)
	}
	if strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("campo 'name' obbligatorio mancante nella ricetta")
	}

	for i, f := range r.Files {
		p := strings.TrimSpace(ExpandVars(f.Path, r.Variables))
		if p == "" {
			return fmt.Errorf("files[%d]: percorso 'path'/'file' mancante", i)
		}
		if !isUnexpandedVarPrefix(p) && !strings.HasPrefix(p, "/") {
			return fmt.Errorf("files[%d] (%s): il percorso target deve essere assoluto (iniziare con '/')", i, p)
		}
		if hasDotDotSegment(p) {
			return fmt.Errorf("files[%d] (%s): path traversal '..' non consentito", i, p)
		}
		if f.Content != "" && strings.TrimSpace(f.Source) != "" {
			return fmt.Errorf("files[%d] (%s): 'content' e 'source' sono mutuamente esclusivi", i, p)
		}
		if f.Append && strings.TrimSpace(f.Source) != "" {
			return fmt.Errorf("files[%d] (%s): 'append' non può essere combinato con 'source'", i, p)
		}
		if strings.TrimSpace(f.Mode) != "" {
			if _, err := ParseFileMode(f.Mode); err != nil {
				return fmt.Errorf("files[%d] (%s): %w", i, p, err)
			}
		}
	}

	for i, u := range r.Users {
		rawName := strings.TrimSpace(u.Name)
		if rawName == "" {
			return fmt.Errorf("users[%d]: campo 'name' mancante", i)
		}
		expandedName := strings.TrimSpace(ExpandVars(rawName, r.Variables))
		if !containsVarPlaceholder(expandedName) && !validUsernameRe.MatchString(expandedName) {
			return fmt.Errorf("users[%d]: username POSIX non valido %q", i, expandedName)
		}
		if u.UID < 0 {
			return fmt.Errorf("users[%d] (%s): UID negativo non valido (%d)", i, rawName, u.UID)
		}
	}

	for i, c := range r.Commands {
		if strings.TrimSpace(c.Run) == "" {
			return fmt.Errorf("commands[%d]: comando 'run' vuoto", i)
		}
		if c.Creates != "" && (!strings.HasPrefix(c.Creates, "/") || hasDotDotSegment(c.Creates)) {
			return fmt.Errorf("commands[%d]: 'creates' deve essere un percorso assoluto privo di '..': %q", i, c.Creates)
		}
	}

	for i, s := range r.Services {
		if strings.TrimSpace(s.Name) == "" {
			return fmt.Errorf("services[%d]: nome servizio mancante", i)
		}
		act := s.Action
		if act == "" {
			act = ServiceEnable
		}
		switch act {
		case ServiceEnable, ServiceDisable, ServiceStart, ServiceStop, ServiceMask:
		default:
			return fmt.Errorf("services[%d] (%s): azione non valida %q (valori ammessi: enable, disable, start, stop, mask)", i, s.Name, act)
		}
	}

	for i, c := range r.PostInstall {
		if strings.TrimSpace(c.Run) == "" {
			return fmt.Errorf("post_install[%d]: comando 'run' vuoto", i)
		}
		if c.Creates != "" && (!strings.HasPrefix(c.Creates, "/") || hasDotDotSegment(c.Creates)) {
			return fmt.Errorf("post_install[%d]: 'creates' deve essere un percorso assoluto privo di '..': %q", i, c.Creates)
		}
	}

	if strings.TrimSpace(r.Sysroot) != "" && hasDotDotSegment(r.Sysroot) {
		return fmt.Errorf("sysroot %q: path traversal '..' non consentito", r.Sysroot)
	}
	for _, sr := range r.Sysroots {
		if strings.TrimSpace(sr) != "" && hasDotDotSegment(sr) {
			return fmt.Errorf("sysroot %q: path traversal '..' non consentito", sr)
		}
	}

	return nil
}

// OverlayDirs restituisce l'elenco ordinato e deduplicato delle directory overlay (sysroot)
// da applicare sul target (prima quelle delle ricette incluse, poi quella della ricetta principale).
func (r *Recipe) OverlayDirs() []string {
	var dirs []string
	seen := make(map[string]bool)
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		dirs = append(dirs, p)
	}
	for _, s := range r.Sysroots {
		add(s)
	}
	add(r.Sysroot)
	return dirs
}

// ParseFileMode converte una stringa ottale (es. "0644" o "755") in os.FileMode.
func ParseFileMode(raw string) (os.FileMode, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "0o")
	s = strings.TrimPrefix(s, "0O")
	val, err := strconv.ParseUint(s, 8, 32)
	if err != nil || val > 07777 {
		return 0, fmt.Errorf("permessi ottali non validi: %q", raw)
	}
	return os.FileMode(val), nil
}

func hasDotDotSegment(p string) bool {
	normalized := strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return true
		}
	}
	clean := filepath.Clean(p)
	return clean == ".." || strings.HasPrefix(clean, "../")
}

func containsVarPlaceholder(s string) bool {
	return (strings.Contains(s, "${") && strings.Contains(s, "}")) ||
		(strings.Contains(s, "{{") && strings.Contains(s, "}}"))
}

func isUnexpandedVarPrefix(s string) bool {
	return strings.HasPrefix(s, "${") || strings.HasPrefix(s, "{{")
}

// ExpandVars espande ${VAR}, ${VAR:-default} e {{VAR}} usando la mappa vars.
// Le variabili non definite senza valore di default vengono lasciate invariate
// (così le variabili d'ambiente runtime della shell nei comandi non vengono corrotte).
func ExpandVars(input string, vars map[string]string) string {
	if input == "" || len(vars) == 0 {
		return input
	}

	// 1. Espansione {{ VAR }}
	out := expandDoubleBraces(input, vars)

	// 2. Espansione ${VAR} e ${VAR:-fallback}
	var b strings.Builder
	b.Grow(len(out))
	for i := 0; i < len(out); i++ {
		if out[i] == '$' && i+1 < len(out) && out[i+1] == '{' {
			end := strings.IndexByte(out[i+2:], '}')
			if end >= 0 {
				expr := out[i+2 : i+2+end]
				key, defVal, hasDef := strings.Cut(expr, ":-")
				key = strings.TrimSpace(key)
				if val, ok := vars[key]; ok {
					b.WriteString(val)
					i += 2 + end
					continue
				} else if hasDef {
					b.WriteString(defVal)
					i += 2 + end
					continue
				}
			}
		}
		b.WriteByte(out[i])
	}
	return b.String()
}

func expandDoubleBraces(input string, vars map[string]string) string {
	if !strings.Contains(input, "{{") {
		return input
	}
	var b strings.Builder
	b.Grow(len(input))
	rest := input
	for {
		start := strings.Index(rest, "{{")
		if start < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:start])
		afterStart := rest[start+2:]
		end := strings.Index(afterStart, "}}")
		if end < 0 {
			b.WriteString(rest[start:])
			break
		}
		key := strings.TrimSpace(afterStart[:end])
		if val, ok := vars[key]; ok {
			b.WriteString(val)
		} else {
			b.WriteString(rest[start : start+2+end+2])
		}
		rest = afterStart[end+2:]
	}
	return b.String()
}
