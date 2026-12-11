package chef

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"penguins-eggs/src/detect"
	"penguins-eggs/src/sys"
)

// CommandRunner astrae l'esecuzione di comandi di sistema o in chroot (default: sys.RunCmd).
type CommandRunner interface {
	Run(rootDir string, name string, args ...string) error
}

type sysCommandRunner struct{}

func (sysCommandRunner) Run(rootDir string, name string, args ...string) error {
	return sys.RunCmd(rootDir, name, args...)
}

// EngineOptions configura l'esecuzione di una o più ricette Chef.
type EngineOptions struct {
	RootDir       string                // Root target ("/" per host corrente, oppure chroot/liveroot)
	DryRun        bool                  // Simula l'esecuzione stampando il piano senza modificare il sistema
	AssumeYes     bool                  // Salta la richiesta di conferma interattiva (--yes / -y)
	PromptConfirm bool                  // Se true e !AssumeYes e !DryRun, chiede conferma [S/n] prima di procedere
	Variables     map[string]string     // Override variabili da riga di comando (--var KEY=VAL)
	PkgManager    detect.PackageManager // Opzionale: se nil viene rilevato automaticamente su RootDir
	DistroID      string                // Opzionale: se vuoto viene letto da <RootDir>/etc/os-release
	DistroLike    string                // Opzionale: ID_LIKE da <RootDir>/etc/os-release
	In            io.Reader             // Input per conferme interattive (default: os.Stdin)
	Out           io.Writer             // Stream di log avanzamento (default: os.Stdout)
	Runner        CommandRunner         // Runner comandi (default: sys.RunCmd)
}

// Engine esegue in modo sequenziale e idempotente gli step di una ricetta YAML.
type Engine struct {
	opts EngineOptions
}

// NewEngine inizializza il motore di provisioning Chef applicando i valori predefiniti.
func NewEngine(opts EngineOptions) *Engine {
	if strings.TrimSpace(opts.RootDir) == "" {
		opts.RootDir = "/"
	} else {
		opts.RootDir = filepath.Clean(opts.RootDir)
	}
	if opts.In == nil {
		opts.In = os.Stdin
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.Runner == nil {
		opts.Runner = sysCommandRunner{}
	}
	return &Engine{opts: opts}
}

// Cook valida ed esegue (o simula in --dry-run) una ricetta sul filesystem target.
func (e *Engine) Cook(recipe *Recipe) (*CookReport, error) {
	if err := recipe.Validate(); err != nil {
		return nil, fmt.Errorf("validazione ricetta fallita: %w", err)
	}

	rootDir := e.opts.RootDir
	distroID, distroLike := e.opts.DistroID, e.opts.DistroLike
	if distroID == "" {
		distroID, distroLike = detectOSRelease(rootDir)
	}

	pkgMgr := e.opts.PkgManager
	if pkgMgr == nil {
		detected, err := detect.DetectPackageManager(rootDir, detect.DefaultPackageManagers())
		if err == nil {
			pkgMgr = detected
		}
	}
	pmName := ""
	if pkgMgr != nil {
		pmName = pkgMgr.Name()
	}

	if !recipe.SupportsDistro(distroID, distroLike, pmName) {
		return nil, fmt.Errorf("la ricetta %q supporta solo [%s] (sistema rilevato: distro=%q, pm=%q)",
			recipe.Name, strings.Join(recipe.Distros, ", "), distroID, pmName)
	}

	if !e.opts.DryRun {
		if _, isDefaultRunner := e.opts.Runner.(sysCommandRunner); isDefaultRunner && rootDir == "/" && os.Geteuid() != 0 {
			return nil, fmt.Errorf("chef cook su '/' richiede privilegi di root (esegui con sudo oppure usa --dry-run)")
		}
		if e.opts.PromptConfirm && !e.opts.AssumeYes {
			if err := e.confirmExecution(recipe, rootDir); err != nil {
				return nil, err
			}
		}
	}

	vars := e.buildVariables(recipe, distroID, pmName, rootDir)

	report := &CookReport{
		RecipeName: recipe.Name,
		RootDir:    rootDir,
		DistroID:   distroID,
		PkgManager: pmName,
		DryRun:     e.opts.DryRun,
	}

	prefix := "==>"
	if e.opts.DryRun {
		prefix = "[dry-run]"
	}
	pmLabel := pmName
	if pmLabel == "" {
		pmLabel = "n/d"
	}
	distroLabel := distroID
	if distroLabel == "" {
		distroLabel = "generic"
	}
	fmt.Fprintf(e.opts.Out, "%s Chef cook %q su %s (distro: %s, pm: %s)\n",
		prefix, recipe.Name, rootDir, distroLabel, pmLabel)

	// 1. Rimozione pacchetti non desiderati
	pkgsToRemove := expandStringSlice(recipe.Packages.ResolveRemove(distroID, distroLike, pmName), vars)
	if len(pkgsToRemove) > 0 {
		if err := e.stepPackagesRemove(report, pkgMgr, pkgsToRemove); err != nil {
			return report, err
		}
	}

	// 2. Installazione pacchetti
	pkgsToInstall := expandStringSlice(recipe.Packages.ResolveInstall(distroID, distroLike, pmName), vars)
	if len(pkgsToInstall) > 0 {
		if err := e.stepPackagesInstall(report, pkgMgr, pkgsToInstall); err != nil {
			return report, err
		}
	}

	// 3. Creazione / configurazione utenti
	for _, u := range recipe.Users {
		if err := e.stepUser(report, u, vars); err != nil {
			return report, err
		}
	}

	// 4. Applicazione overlay sysroot (inclusi eventuali sysroot delle ricette base)
	for _, overlayDir := range recipe.OverlayDirs() {
		expandedOverlay := ExpandVars(overlayDir, vars)
		if err := e.stepSysroot(report, expandedOverlay); err != nil {
			return report, err
		}
	}

	// 5. Scrittura / aggiornamento idempotente file di configurazione
	for _, f := range recipe.Files {
		if err := e.stepFile(report, f, vars); err != nil {
			return report, err
		}
	}

	// 6. Esecuzione sequenziale comandi
	for _, c := range recipe.Commands {
		if err := e.stepCommand(report, "command", c, vars); err != nil {
			return report, err
		}
	}

	// 7. Configurazione servizi di sistema
	for _, s := range recipe.Services {
		if err := e.stepService(report, s, vars); err != nil {
			return report, err
		}
	}

	// 8. Hook post-install finali
	for _, c := range recipe.PostInstall {
		if err := e.stepCommand(report, "post_install", c, vars); err != nil {
			return report, err
		}
	}

	fmt.Fprintf(e.opts.Out, "%s Ricetta %q completata (%d step elaborati).\n",
		prefix, recipe.Name, len(report.Steps))
	return report, nil
}

func (e *Engine) confirmExecution(recipe *Recipe, rootDir string) error {
	fmt.Fprintf(e.opts.Out, "Ricetta: %s", recipe.Name)
	if recipe.Description != "" {
		fmt.Fprintf(e.opts.Out, " — %s", recipe.Description)
	}
	fmt.Fprintln(e.opts.Out)
	fmt.Fprintf(e.opts.Out, "Applicare la ricetta su %s? [S/n]: ", rootDir)

	reader := bufio.NewReader(e.opts.In)
	line, readErr := reader.ReadString('\n')
	if readErr != nil && len(strings.TrimSpace(line)) == 0 {
		return fmt.Errorf("input non interattivo: passa il flag --yes (-y) per autorizzare l'esecuzione della ricetta %q", recipe.Name)
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	if ans != "" && ans != "s" && ans != "si" && ans != "sì" && ans != "y" && ans != "yes" {
		return fmt.Errorf("esecuzione ricetta %q annullata dall'utente", recipe.Name)
	}
	return nil
}

func (e *Engine) buildVariables(recipe *Recipe, distroID, pmName, rootDir string) map[string]string {
	vars := map[string]string{
		"DISTRO":      distroID,
		"PKG_MANAGER": pmName,
		"ROOT_DIR":    rootDir,
		"ARCH":        runtime.GOARCH,
	}
	for k, v := range recipe.Variables {
		vars[k] = v
	}
	for k, v := range e.opts.Variables {
		vars[k] = v
	}
	return vars
}

func (e *Engine) recordStep(report *CookReport, kind, target string, status StepStatus, detail string) {
	report.Steps = append(report.Steps, StepResult{
		Kind:   kind,
		Target: target,
		Status: status,
		Detail: detail,
	})
	switch status {
	case StepDryRun:
		fmt.Fprintf(e.opts.Out, "  [dry-run] %-12s %s (%s)\n", kind+":", target, detail)
	case StepSkipped:
		fmt.Fprintf(e.opts.Out, "  [skip]    %-12s %s (%s)\n", kind+":", target, detail)
	case StepExecuted:
		fmt.Fprintf(e.opts.Out, "  [ok]      %-12s %s (%s)\n", kind+":", target, detail)
	}
}

func (e *Engine) stepPackagesRemove(report *CookReport, pkgMgr detect.PackageManager, pkgs []string) error {
	joined := strings.Join(pkgs, ", ")
	if pkgMgr == nil {
		return fmt.Errorf("nessun package manager supportato rilevato in %s per rimuovere [%s]", e.opts.RootDir, joined)
	}
	if e.opts.DryRun {
		e.recordStep(report, "packages", joined, StepDryRun, "remove via "+pkgMgr.Name())
		return nil
	}

	var installed []string
	for _, p := range pkgs {
		if pkgMgr.IsInstalled(e.opts.RootDir, p) {
			installed = append(installed, p)
		}
	}
	if len(installed) == 0 {
		e.recordStep(report, "packages", joined, StepSkipped, "pacchetti già assenti")
		return nil
	}
	if err := pkgMgr.Remove(e.opts.RootDir, installed...); err != nil {
		return fmt.Errorf("rimozione pacchetti [%s] tramite %s: %w", strings.Join(installed, ", "), pkgMgr.Name(), err)
	}
	e.recordStep(report, "packages", strings.Join(installed, ", "), StepExecuted, "rimossi tramite "+pkgMgr.Name())
	return nil
}

func (e *Engine) stepPackagesInstall(report *CookReport, pkgMgr detect.PackageManager, pkgs []string) error {
	joined := strings.Join(pkgs, ", ")
	if pkgMgr == nil {
		return fmt.Errorf("nessun package manager supportato rilevato in %s per installare [%s]", e.opts.RootDir, joined)
	}
	if e.opts.DryRun {
		e.recordStep(report, "packages", joined, StepDryRun, "install via "+pkgMgr.Name())
		return nil
	}

	var missing []string
	for _, p := range pkgs {
		if !pkgMgr.IsInstalled(e.opts.RootDir, p) {
			missing = append(missing, p)
		}
	}
	if len(missing) == 0 {
		e.recordStep(report, "packages", joined, StepSkipped, "tutti i pacchetti sono già installati")
		return nil
	}
	if err := pkgMgr.Install(e.opts.RootDir, missing...); err != nil {
		return fmt.Errorf("installazione pacchetti [%s] tramite %s: %w", strings.Join(missing, ", "), pkgMgr.Name(), err)
	}
	e.recordStep(report, "packages", strings.Join(missing, ", "), StepExecuted, "installati tramite "+pkgMgr.Name())
	return nil
}

func (e *Engine) stepUser(report *CookReport, u UserStep, vars map[string]string) error {
	name := strings.TrimSpace(ExpandVars(u.Name, vars))
	if !validUsernameRe.MatchString(name) {
		return fmt.Errorf("username POSIX non valido dopo espansione variabili: %q", name)
	}
	shell := strings.TrimSpace(ExpandVars(u.Shell, vars))
	password := ExpandVars(u.Password, vars)
	groups := expandStringSlice(u.Groups, vars)

	if e.opts.DryRun {
		detail := "create user"
		if len(groups) > 0 {
			detail += " (groups: " + strings.Join(groups, ",") + ")"
		}
		e.recordStep(report, "users", name, StepDryRun, detail)
		return nil
	}

	changed, detail, err := ensureUserAccount(e.opts.RootDir, UserStep{
		Name:       name,
		Password:   password,
		UID:        u.UID,
		Shell:      shell,
		Groups:     groups,
		CreateHome: u.CreateHome,
		System:     u.System,
	})
	if err != nil {
		return fmt.Errorf("configurazione utente %q: %w", name, err)
	}
	if !changed {
		e.recordStep(report, "users", name, StepSkipped, detail)
	} else {
		e.recordStep(report, "users", name, StepExecuted, detail)
	}
	return nil
}

func (e *Engine) stepSysroot(report *CookReport, overlayDir string) error {
	st, err := os.Stat(overlayDir)
	if err != nil || !st.IsDir() {
		return fmt.Errorf("directory overlay sysroot non trovata: %s", overlayDir)
	}

	if e.opts.DryRun {
		count, cErr := countOverlayEntries(overlayDir)
		if cErr != nil {
			return cErr
		}
		e.recordStep(report, "sysroot", overlayDir, StepDryRun, fmt.Sprintf("%d file/link da applicare", count))
		return nil
	}

	changed, total, err := applyOverlayTreeIdempotent(overlayDir, e.opts.RootDir)
	if err != nil {
		return fmt.Errorf("applicazione sysroot %s: %w", overlayDir, err)
	}
	if changed == 0 {
		e.recordStep(report, "sysroot", overlayDir, StepSkipped, fmt.Sprintf("overlay già allineato (%d elementi)", total))
	} else {
		e.recordStep(report, "sysroot", overlayDir, StepExecuted, fmt.Sprintf("aggiornati %d/%d elementi", changed, total))
	}
	return nil
}

func (e *Engine) stepFile(report *CookReport, f FileStep, vars map[string]string) error {
	targetRel := ExpandVars(f.Path, vars)
	fullDest, err := safeJoinRoot(e.opts.RootDir, targetRel)
	if err != nil {
		return err
	}

	var desired []byte
	mode := os.FileMode(0644)
	hasExplicitMode := strings.TrimSpace(f.Mode) != ""
	if hasExplicitMode {
		m, mErr := ParseFileMode(f.Mode)
		if mErr != nil {
			return mErr
		}
		mode = m
	}

	if strings.TrimSpace(f.Source) != "" {
		srcPath := ExpandVars(f.Source, vars)
		srcInfo, sErr := os.Stat(srcPath)
		if sErr != nil {
			return fmt.Errorf("file sorgente %s per %s non trovato: %w", srcPath, targetRel, sErr)
		}
		if !hasExplicitMode {
			mode = srcInfo.Mode().Perm()
		}
		if !e.opts.DryRun {
			raw, rErr := os.ReadFile(srcPath)
			if rErr != nil {
				return fmt.Errorf("lettura sorgente %s: %w", srcPath, rErr)
			}
			desired = raw
		}
	} else {
		desired = []byte(ExpandVars(f.Content, vars))
	}

	if e.opts.DryRun {
		action := fmt.Sprintf("write (%04o)", mode)
		if f.Append {
			action = fmt.Sprintf("append (%04o)", mode)
		} else if f.Source != "" {
			action = fmt.Sprintf("copy from %s (%04o)", filepath.Base(f.Source), mode)
		}
		e.recordStep(report, "file", targetRel, StepDryRun, action)
		return nil
	}

	ownerSpec := strings.TrimSpace(ExpandVars(f.Owner, vars))

	if f.Append {
		existing, readErr := os.ReadFile(fullDest)
		snippet := string(desired)
		if readErr == nil && strings.Contains(string(existing), snippet) {
			e.recordStep(report, "file", targetRel, StepSkipped, "blocco già presente")
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(fullDest), 0755); err != nil {
			return err
		}
		var combined bytes.Buffer
		if len(existing) > 0 {
			combined.Write(existing)
			if existing[len(existing)-1] != '\n' && (len(desired) == 0 || desired[0] != '\n') {
				combined.WriteByte('\n')
			}
		}
		combined.Write(desired)
		if err := os.WriteFile(fullDest, combined.Bytes(), mode); err != nil {
			return fmt.Errorf("append su %s: %w", fullDest, err)
		}
		_ = os.Chmod(fullDest, mode)
		if ownerSpec != "" {
			if err := applyFileOwner(e.opts.RootDir, fullDest, ownerSpec); err != nil {
				return err
			}
		}
		e.recordStep(report, "file", targetRel, StepExecuted, fmt.Sprintf("accodato (%04o)", mode))
		return nil
	}

	if st, statErr := os.Stat(fullDest); statErr == nil && st.Mode().IsRegular() {
		if existing, rErr := os.ReadFile(fullDest); rErr == nil {
			modeMatch := !hasExplicitMode || st.Mode().Perm() == mode
			if bytes.Equal(existing, desired) && modeMatch && ownerSpec == "" {
				e.recordStep(report, "file", targetRel, StepSkipped, "contenuto già allineato")
				return nil
			}
		}
	}

	if err := os.MkdirAll(filepath.Dir(fullDest), 0755); err != nil {
		return fmt.Errorf("creazione directory per %s: %w", fullDest, err)
	}
	if err := os.WriteFile(fullDest, desired, mode); err != nil {
		return fmt.Errorf("scrittura %s: %w", fullDest, err)
	}
	if err := os.Chmod(fullDest, mode); err != nil {
		return fmt.Errorf("chmod %s: %w", fullDest, err)
	}
	if ownerSpec != "" {
		if err := applyFileOwner(e.opts.RootDir, fullDest, ownerSpec); err != nil {
			return err
		}
	}
	e.recordStep(report, "file", targetRel, StepExecuted, fmt.Sprintf("scritto (%d byte, %04o)", len(desired), mode))
	return nil
}

func (e *Engine) stepCommand(report *CookReport, kind string, c CommandStep, vars map[string]string) error {
	runCmd := strings.TrimSpace(ExpandVars(c.Run, vars))
	label := strings.TrimSpace(ExpandVars(c.Name, vars))
	if label == "" {
		label = runCmd
	}
	creates := strings.TrimSpace(ExpandVars(c.Creates, vars))
	unless := strings.TrimSpace(ExpandVars(c.Unless, vars))

	if creates != "" {
		fullCreates, err := safeJoinRoot(e.opts.RootDir, creates)
		if err != nil {
			return err
		}
		if _, statErr := os.Lstat(fullCreates); statErr == nil {
			e.recordStep(report, kind, label, StepSkipped, "creates già esistente: "+creates)
			return nil
		}
	}

	if e.opts.DryRun {
		e.recordStep(report, kind, label, StepDryRun, runCmd)
		return nil
	}

	if unless != "" {
		if err := e.opts.Runner.Run(e.opts.RootDir, "/bin/sh", "-c", unless); err == nil {
			e.recordStep(report, kind, label, StepSkipped, "condizione unless soddisfatta")
			return nil
		}
	}

	if err := e.opts.Runner.Run(e.opts.RootDir, "/bin/sh", "-e", "-c", runCmd); err != nil {
		return fmt.Errorf("%s %q fallito: %w", kind, label, err)
	}
	e.recordStep(report, kind, label, StepExecuted, "eseguito")
	return nil
}

func (e *Engine) stepService(report *CookReport, s ServiceStep, vars map[string]string) error {
	name := strings.TrimSpace(ExpandVars(s.Name, vars))
	action := s.Action
	if action == "" {
		action = ServiceEnable
	}

	if e.opts.DryRun {
		e.recordStep(report, "service", name, StepDryRun, string(action))
		return nil
	}

	status, detail, err := applyServiceAction(e.opts.RootDir, name, action, e.opts.Runner)
	if err != nil {
		return fmt.Errorf("servizio %s (%s): %w", name, action, err)
	}
	e.recordStep(report, "service", name, status, detail)
	return nil
}

func applyServiceAction(rootDir, name string, action ServiceAction, runner CommandRunner) (StepStatus, string, error) {
	isChroot := rootDir != "" && rootDir != "/"

	// In chroot / liveroot non c'è un PID 1 attivo per start/stop runtime
	if isChroot && (action == ServiceStart || action == ServiceStop) {
		return StepSkipped, fmt.Sprintf("%s ignorato in ambiente chroot/liveroot", action), nil
	}

	hasSystemd := sys.FileExists(rootDir, "bin/systemctl") || sys.FileExists(rootDir, "usr/bin/systemctl")
	hasOpenRC := sys.FileExists(rootDir, "sbin/rc-update") || sys.FileExists(rootDir, "usr/sbin/rc-update")
	hasUpdateRCD := sys.FileExists(rootDir, "usr/sbin/update-rc.d") || sys.FileExists(rootDir, "sbin/update-rc.d")

	unitName := name
	if hasSystemd && !strings.Contains(unitName, ".") {
		unitName = name + ".service"
	}

	switch {
	case hasSystemd:
		switch action {
		case ServiceMask:
			maskLink := filepath.Join(rootDir, "etc/systemd/system", unitName)
			if target, err := os.Readlink(maskLink); err == nil && target == "/dev/null" {
				return StepSkipped, "già mascherato (/dev/null)", nil
			}
			if err := runner.Run(rootDir, "systemctl", "mask", unitName); err != nil {
				return "", "", err
			}
			return StepExecuted, "systemctl mask", nil

		case ServiceEnable:
			if runner.Run(rootDir, "systemctl", "is-enabled", "--quiet", unitName) == nil {
				return StepSkipped, "servizio già abilitato", nil
			}
			if err := runner.Run(rootDir, "systemctl", "enable", unitName); err != nil {
				return "", "", err
			}
			return StepExecuted, "systemctl enable", nil

		case ServiceDisable:
			if runner.Run(rootDir, "systemctl", "is-enabled", "--quiet", unitName) != nil {
				return StepSkipped, "servizio già disabilitato", nil
			}
			if err := runner.Run(rootDir, "systemctl", "disable", unitName); err != nil {
				return "", "", err
			}
			return StepExecuted, "systemctl disable", nil

		case ServiceStart:
			if runner.Run(rootDir, "systemctl", "is-active", "--quiet", unitName) == nil {
				return StepSkipped, "servizio già attivo", nil
			}
			if err := runner.Run(rootDir, "systemctl", "start", unitName); err != nil {
				return "", "", err
			}
			return StepExecuted, "systemctl start", nil

		case ServiceStop:
			if runner.Run(rootDir, "systemctl", "is-active", "--quiet", unitName) != nil {
				return StepSkipped, "servizio già fermo", nil
			}
			if err := runner.Run(rootDir, "systemctl", "stop", unitName); err != nil {
				return "", "", err
			}
			return StepExecuted, "systemctl stop", nil
		}

	case hasOpenRC:
		runlevelLink := filepath.Join(rootDir, "etc/runlevels/default", name)
		switch action {
		case ServiceEnable:
			if _, err := os.Lstat(runlevelLink); err == nil {
				return StepSkipped, "già abilitato in OpenRC default", nil
			}
			if err := runner.Run(rootDir, "rc-update", "add", name, "default"); err != nil {
				return "", "", err
			}
			return StepExecuted, "rc-update add default", nil
		case ServiceDisable, ServiceMask:
			if _, err := os.Lstat(runlevelLink); os.IsNotExist(err) {
				return StepSkipped, "già disabilitato in OpenRC default", nil
			}
			if err := runner.Run(rootDir, "rc-update", "del", name, "default"); err != nil {
				return "", "", err
			}
			return StepExecuted, "rc-update del default", nil
		case ServiceStart, ServiceStop:
			if err := runner.Run(rootDir, "rc-service", name, string(action)); err != nil {
				return "", "", err
			}
			return StepExecuted, "rc-service " + string(action), nil
		}

	case hasUpdateRCD:
		switch action {
		case ServiceEnable:
			if err := runner.Run(rootDir, "update-rc.d", name, "defaults"); err != nil {
				return "", "", err
			}
			return StepExecuted, "update-rc.d defaults", nil
		case ServiceDisable, ServiceMask:
			if err := runner.Run(rootDir, "update-rc.d", "-f", name, "remove"); err != nil {
				return "", "", err
			}
			return StepExecuted, "update-rc.d remove", nil
		case ServiceStart, ServiceStop:
			if err := runner.Run(rootDir, "service", name, string(action)); err != nil {
				return "", "", err
			}
			return StepExecuted, "service " + string(action), nil
		}
	}

	// Fallback puro su filesystem per chroot minimali senza binari init installati: mask tramite symlink /dev/null
	if action == ServiceMask {
		maskLink := filepath.Join(rootDir, "etc/systemd/system", name+".service")
		if target, err := os.Readlink(maskLink); err == nil && target == "/dev/null" {
			return StepSkipped, "già mascherato (/dev/null)", nil
		}
		if err := os.MkdirAll(filepath.Dir(maskLink), 0755); err != nil {
			return "", "", err
		}
		_ = os.Remove(maskLink)
		if err := os.Symlink("/dev/null", maskLink); err != nil {
			return "", "", err
		}
		return StepExecuted, "symlink mask -> /dev/null", nil
	}

	return "", "", fmt.Errorf("nessun gestore servizi supportato (systemctl, rc-update, update-rc.d) trovato in %s", rootDir)
}

// ensureUserAccount crea o allinea in Go puro (zero CGO) un account utente in <rootDir>/etc/{passwd,shadow,group,gshadow}.
func ensureUserAccount(rootDir string, u UserStep) (bool, string, error) {
	etcDir := filepath.Join(rootDir, "etc")
	if err := os.MkdirAll(etcDir, 0755); err != nil {
		return false, "", err
	}

	passwdPath := filepath.Join(etcDir, "passwd")
	shadowPath := filepath.Join(etcDir, "shadow")
	groupPath := filepath.Join(etcDir, "group")
	gshadowPath := filepath.Join(etcDir, "gshadow")

	ensureFileExists(passwdPath, 0644)
	ensureFileExists(groupPath, 0644)
	ensureFileExists(shadowPath, 0640)

	usersByName, usedUIDs, err := inspectIDFile(passwdPath)
	if err != nil {
		return false, "", err
	}
	groupsByName, usedGIDs, err := inspectIDFile(groupPath)
	if err != nil {
		return false, "", err
	}

	existingUID, userExists := usersByName[u.Name]
	existingGID, groupExists := groupsByName[u.Name]

	changed := false
	uid := existingUID
	gid := existingGID

	if !userExists {
		if u.UID > 0 {
			uid = u.UID
		} else if u.System {
			uid = allocateNextID(usedUIDs, 200, 999)
		} else {
			uid = allocateNextID(usedUIDs, 1000, 59999)
		}

		if groupExists {
			gid = existingGID
		} else if !usedGIDs[uid] {
			gid = uid
		} else if u.System {
			gid = allocateNextID(usedGIDs, 200, 999)
		} else {
			gid = allocateNextID(usedGIDs, 1000, 59999)
		}

		shell := u.Shell
		if shell == "" {
			shell = "/bin/bash"
			if !sys.RegularFileExists(filepath.Join(rootDir, "bin/bash")) && !sys.RegularFileExists(filepath.Join(rootDir, "usr/bin/bash")) {
				shell = "/bin/sh"
			}
		}

		homeDir := "/nonexistent"
		if u.CreateHome {
			homeDir = "/home/" + u.Name
		} else if u.System {
			homeDir = "/var/lib/" + u.Name
		}

		passHash := "!"
		if u.Password != "" {
			h, hErr := sys.HashShadowPassword(u.Password)
			if hErr != nil {
				return false, "", hErr
			}
			passHash = h
		}

		if !groupExists {
			if err := appendAccountLine(groupPath, fmt.Sprintf("%s:x:%d:", u.Name, gid), 0644); err != nil {
				return false, "", err
			}
			if sys.RegularFileExists(gshadowPath) {
				_ = appendAccountLine(gshadowPath, fmt.Sprintf("%s:!::", u.Name), 0640)
			}
			usedGIDs[gid] = true
		}

		if err := appendAccountLine(passwdPath, fmt.Sprintf("%s:x:%d:%d:%s:%s:%s", u.Name, uid, gid, u.Name, homeDir, shell), 0644); err != nil {
			return false, "", err
		}
		if err := upsertShadowEntry(shadowPath, u.Name, passHash); err != nil {
			return false, "", err
		}
		changed = true
	}

	if u.CreateHome {
		homeFull := filepath.Join(rootDir, "home", u.Name)
		if _, statErr := os.Stat(homeFull); os.IsNotExist(statErr) {
			if err := os.MkdirAll(homeFull, 0755); err != nil {
				return false, "", err
			}
			skelDir := filepath.Join(etcDir, "skel")
			if st, sErr := os.Stat(skelDir); sErr == nil && st.IsDir() {
				if err := sys.CopyTreePreserving(skelDir, homeFull); err != nil {
					return false, "", err
				}
			}
			_ = chownTreeBestEffort(homeFull, uid, gid)
			changed = true
		}
	}

	if len(u.Groups) > 0 {
		grpChanged, gErr := ensureSupplementaryGroups(groupPath, u.Name, u.Groups, usedGIDs)
		if gErr != nil {
			return false, "", gErr
		}
		if grpChanged {
			changed = true
		}
	}

	if !changed {
		return false, "account già presente e allineato", nil
	}
	return true, fmt.Sprintf("uid=%d", uid), nil
}

func inspectIDFile(path string) (map[string]int, map[int]bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	ids := make(map[int]bool)
	nameToID := make(map[string]int)

	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(line, ":")
		if len(fields) < 3 {
			continue
		}
		if id, cErr := strconv.Atoi(fields[2]); cErr == nil {
			ids[id] = true
			nameToID[fields[0]] = id
		} else {
			nameToID[fields[0]] = 0
		}
	}
	return nameToID, ids, nil
}

func lookupAccountID(path, targetName string) (int, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) >= 3 && fields[0] == targetName {
			if id, err := strconv.Atoi(fields[2]); err == nil {
				return id, true
			}
		}
	}
	return 0, false
}

func allocateNextID(used map[int]bool, minID, maxID int) int {
	for id := minID; id <= maxID; id++ {
		if !used[id] {
			return id
		}
	}
	return minID
}

func ensureFileExists(path string, perm os.FileMode) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		_ = os.WriteFile(path, nil, perm)
	}
}

func appendAccountLine(path, line string, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, perm)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(line + "\n")
	return err
}

func upsertShadowEntry(shadowPath, username, passHash string) error {
	raw, err := os.ReadFile(shadowPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	entry := fmt.Sprintf("%s:%s:19750:0:99999:7:::", username, passHash)
	lines := strings.Split(string(raw), "\n")
	var out []string
	replaced := false
	for _, ln := range lines {
		if ln == "" {
			continue
		}
		if strings.SplitN(ln, ":", 2)[0] == username {
			out = append(out, entry)
			replaced = true
		} else {
			out = append(out, ln)
		}
	}
	if !replaced {
		out = append(out, entry)
	}
	return os.WriteFile(shadowPath, []byte(strings.Join(out, "\n")+"\n"), 0640)
}

func ensureSupplementaryGroups(groupPath, username string, groups []string, usedGIDs map[int]bool) (bool, error) {
	raw, err := os.ReadFile(groupPath)
	if err != nil {
		return false, err
	}

	var lines []string
	for _, ln := range strings.Split(string(raw), "\n") {
		if ln != "" {
			lines = append(lines, ln)
		}
	}

	changed := false
	for _, grp := range groups {
		grp = strings.TrimSpace(grp)
		if grp == "" {
			continue
		}
		found := false
		for i, ln := range lines {
			fields := strings.Split(ln, ":")
			if len(fields) < 4 || fields[0] != grp {
				continue
			}
			found = true
			var members []string
			if fields[3] != "" {
				members = strings.Split(fields[3], ",")
			}
			already := false
			for _, m := range members {
				if m == username {
					already = true
					break
				}
			}
			if !already {
				members = append(members, username)
				fields[3] = strings.Join(members, ",")
				lines[i] = strings.Join(fields, ":")
				changed = true
			}
			break
		}
		if !found {
			gid := allocateNextID(usedGIDs, 1000, 59999)
			usedGIDs[gid] = true
			lines = append(lines, fmt.Sprintf("%s:x:%d:%s", grp, gid, username))
			changed = true
		}
	}

	if !changed {
		return false, nil
	}
	return true, os.WriteFile(groupPath, []byte(strings.Join(lines, "\n")+"\n"), 0644)
}

func chownTreeBestEffort(root string, uid, gid int) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		_ = os.Lchown(path, uid, gid)
		return nil
	})
}

func applyFileOwner(rootDir, targetPath, ownerSpec string) error {
	userPart, groupPart, hasGroup := strings.Cut(ownerSpec, ":")
	uid := -1
	gid := -1

	if strings.TrimSpace(userPart) != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(userPart)); err == nil {
			uid = n
		} else if userPart == "root" {
			uid = 0
		} else if found, ok := lookupAccountID(filepath.Join(rootDir, "etc/passwd"), strings.TrimSpace(userPart)); ok {
			uid = found
		} else {
			return fmt.Errorf("owner utente %q non trovato in %s/etc/passwd", userPart, rootDir)
		}
	}

	if hasGroup && strings.TrimSpace(groupPart) != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(groupPart)); err == nil {
			gid = n
		} else if groupPart == "root" {
			gid = 0
		} else if found, ok := lookupAccountID(filepath.Join(rootDir, "etc/group"), strings.TrimSpace(groupPart)); ok {
			gid = found
		} else {
			return fmt.Errorf("owner gruppo %q non trovato in %s/etc/group", groupPart, rootDir)
		}
	}

	if uid < 0 && gid < 0 {
		return nil
	}
	if err := os.Chown(targetPath, uid, gid); err != nil && os.Geteuid() == 0 {
		return fmt.Errorf("chown %s (%s): %w", targetPath, ownerSpec, err)
	}
	return nil
}

func countOverlayEntries(overlayDir string) (int, error) {
	count := 0
	err := filepath.WalkDir(overlayDir, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if path != overlayDir && !d.IsDir() {
			count++
		}
		return nil
	})
	return count, err
}

func applyOverlayTreeIdempotent(srcDir, rootDir string) (int, int, error) {
	changed := 0
	total := 0

	err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if path == srcDir {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		dest, err := safeJoinRoot(rootDir, "/"+filepath.ToSlash(rel))
		if err != nil {
			return err
		}

		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		mode := info.Mode()

		switch {
		case mode&os.ModeSymlink != 0:
			total++
			linkTarget, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if curTarget, rErr := os.Readlink(dest); rErr == nil && curTarget == linkTarget {
				return nil
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
				return err
			}
			_ = os.RemoveAll(dest)
			if err := os.Symlink(linkTarget, dest); err != nil {
				return err
			}
			preserveEntryOwnerBestEffort(info, dest, true)
			changed++

		case mode.IsDir():
			if st, statErr := os.Stat(dest); statErr != nil || !st.IsDir() {
				if err := os.MkdirAll(dest, mode.Perm()); err != nil {
					return err
				}
				_ = os.Chmod(dest, mode.Perm())
				preserveEntryOwnerBestEffort(info, dest, false)
			}

		case mode.IsRegular():
			total++
			srcBytes, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if st, statErr := os.Stat(dest); statErr == nil && st.Mode().IsRegular() {
				if dstBytes, dErr := os.ReadFile(dest); dErr == nil && bytes.Equal(srcBytes, dstBytes) && st.Mode().Perm() == mode.Perm() {
					return nil
				}
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
				return err
			}
			if err := os.WriteFile(dest, srcBytes, mode.Perm()); err != nil {
				return err
			}
			_ = os.Chmod(dest, mode.Perm())
			preserveEntryOwnerBestEffort(info, dest, false)
			changed++
		}
		return nil
	})
	return changed, total, err
}

func preserveEntryOwnerBestEffort(srcInfo os.FileInfo, dst string, isSymlink bool) {
	if os.Geteuid() != 0 {
		return
	}
	if st, ok := srcInfo.Sys().(*syscall.Stat_t); ok {
		if isSymlink {
			_ = os.Lchown(dst, int(st.Uid), int(st.Gid))
		} else {
			_ = os.Chown(dst, int(st.Uid), int(st.Gid))
		}
	}
}

func safeJoinRoot(rootDir, targetPath string) (string, error) {
	trimmed := strings.TrimSpace(targetPath)
	if trimmed == "" || !strings.HasPrefix(trimmed, "/") {
		return "", fmt.Errorf("percorso target non assoluto: %q", targetPath)
	}
	if hasDotDotSegment(trimmed) {
		return "", fmt.Errorf("path traversal '..' rifiutato nel percorso %q", targetPath)
	}
	cleanRoot := filepath.Clean(rootDir)
	if cleanRoot == "" {
		cleanRoot = "/"
	}
	joined := filepath.Join(cleanRoot, strings.TrimPrefix(filepath.Clean(trimmed), "/"))
	if cleanRoot != "/" && joined != cleanRoot && !strings.HasPrefix(joined, cleanRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("percorso %q fuoriesce da rootDir %q", targetPath, cleanRoot)
	}
	return joined, nil
}

func detectOSRelease(rootDir string) (string, string) {
	for _, rel := range []string{"etc/os-release", "usr/lib/os-release"} {
		f, err := os.Open(filepath.Join(rootDir, rel))
		if err != nil {
			continue
		}
		var id, like string
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			val := strings.ToLower(strings.Trim(strings.TrimSpace(v), `"'`))
			switch strings.TrimSpace(k) {
			case "ID":
				id = val
			case "ID_LIKE":
				like = val
			}
		}
		f.Close()
		if id != "" || like != "" {
			return id, like
		}
	}
	return "", ""
}

func expandStringSlice(items []string, vars map[string]string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		if s := strings.TrimSpace(ExpandVars(it, vars)); s != "" {
			out = append(out, s)
		}
	}
	return out
}
