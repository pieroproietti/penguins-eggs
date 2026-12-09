package system

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	ebusyRetries   = 10
	ebusyRetryWait = 100 * time.Millisecond
)

// ValidateWorkDir normalizza workDir e rifiuta percorsi vuoti o pericolosi (come "/").
func ValidateWorkDir(workDir string) (string, error) {
	trimmed := strings.TrimSpace(workDir)
	if trimmed == "" {
		return "", errors.New("eternit: workDir vuoto")
	}
	clean := filepath.Clean(trimmed)
	if !filepath.IsAbs(clean) {
		return "", fmt.Errorf("eternit: workDir deve essere un percorso assoluto: %q", workDir)
	}
	if clean == "/" {
		return "", errors.New("eternit: rifiutato smontaggio su root host '/'")
	}
	return clean, nil
}

// unescapeMountPath decodifica le sequenze ottali usate dal kernel in /proc/mounts
// (es. \040 per spazio, \011 per tab, \012 per newline, \134 per backslash).
func unescapeMountPath(raw string) string {
	if !strings.ContainsRune(raw, '\\') {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+3 < len(raw) {
			oct := raw[i+1 : i+4]
			if val, err := strconv.ParseUint(oct, 8, 8); err == nil {
				b.WriteByte(byte(val))
				i += 3
				continue
			}
		}
		b.WriteByte(raw[i])
	}
	return b.String()
}

// isUnderWorkDir verifica che mountPath coincida con cleanWorkDir o sia un suo sottopercorso,
// evitando falsi positivi di prefisso (es. /home/eggs NON deve toccare /home/eggs-backup).
func isUnderWorkDir(mountPath, cleanWorkDir string) bool {
	return mountPath == cleanWorkDir || strings.HasPrefix(mountPath, cleanWorkDir+"/")
}

// parseWorkDirMounts estrae da un reader in formato /proc/mounts tutti i mount point
// appartenenti a cleanWorkDir, ordinati dal più profondo al più superficiale.
// A parità di profondità (es. self-bind multipli sullo stesso path), rispetta l'ordine LIFO.
func parseWorkDirMounts(r io.Reader, cleanWorkDir string) ([]string, error) {
	type indexedMount struct {
		path  string
		order int
	}

	var found []indexedMount
	scanner := bufio.NewScanner(r)
	idx := 0
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		mp := filepath.Clean(unescapeMountPath(fields[1]))
		if isUnderWorkDir(mp, cleanWorkDir) {
			found = append(found, indexedMount{path: mp, order: idx})
			idx++
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("eternit: errore lettura mount table: %w", err)
	}

	sort.Slice(found, func(i, j int) bool {
		if len(found[i].path) != len(found[j].path) {
			return len(found[i].path) > len(found[j].path)
		}
		// LIFO per mount sovrapposti sullo stesso identico percorso
		return found[i].order > found[j].order
	})

	result := make([]string, len(found))
	for i, m := range found {
		result[i] = m.path
	}
	return result, nil
}

// FindWorkDirMounts legge /proc/mounts e restituisce la lista ordinata bottom-up
// dei mount point ancorati a workDir.
func FindWorkDirMounts(workDir string) ([]string, error) {
	cleanWorkDir, err := ValidateWorkDir(workDir)
	if err != nil {
		return nil, err
	}

	f, err := os.Open("/proc/mounts")
	if err != nil {
		return nil, fmt.Errorf("eternit: impossibile aprire /proc/mounts: %w", err)
	}
	defer f.Close()

	return parseWorkDirMounts(f, cleanWorkDir)
}

// IsMountPoint verifica se targetPath risulta attualmente montato in /proc/mounts.
func IsMountPoint(targetPath string) (bool, error) {
	cleanTarget := filepath.Clean(targetPath)
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return false, err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		if filepath.Clean(unescapeMountPath(fields[1])) == cleanTarget {
			return true, nil
		}
	}
	return false, scanner.Err()
}

// umountPath smonta un singolo percorso con retry bloccante su EBUSY e fallback lazy MNT_DETACH.
func umountPath(path string) error {
	err := syscall.Unmount(path, 0)
	if err == nil {
		return nil
	}
	if !errors.Is(err, syscall.EBUSY) {
		// Se già smontato nel frattempo (EINVAL / ENOENT), non è un errore bloccante
		if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOENT) {
			return nil
		}
		return fmt.Errorf("umount(%q): %w", path, err)
	}

	for attempt := 0; attempt < ebusyRetries; attempt++ {
		time.Sleep(ebusyRetryWait)
		err = syscall.Unmount(path, 0)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.EBUSY) {
			if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOENT) {
				return nil
			}
			return fmt.Errorf("umount(%q): %w", path, err)
		}
	}

	fmt.Fprintf(os.Stderr, "[eternit] %s ancora occupato dopo %d tentativi, forzo lazy detach (MNT_DETACH)\n", path, ebusyRetries)
	if err := syscall.Unmount(path, syscall.MNT_DETACH); err != nil {
		if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOENT) {
			return nil
		}
		return fmt.Errorf("lazy umount(%q): %w", path, err)
	}
	return nil
}

// EternitDecontaminate smonta in sicurezza dal basso verso l'alto tutti i mount point
// presenti sotto workDir e sincronizza i buffer del kernel.
func EternitDecontaminate(workDir string) error {
	cleanWorkDir, err := ValidateWorkDir(workDir)
	if err != nil {
		return err
	}

	mounts, err := FindWorkDirMounts(cleanWorkDir)
	if err != nil {
		return err
	}

	if len(mounts) == 0 {
		return nil
	}

	fmt.Fprintf(os.Stderr, "[eternit] Decontaminazione avviata su %s (%d mount attivi)\n", cleanWorkDir, len(mounts))

	var errs []error
	for _, mp := range mounts {
		if err := umountPath(mp); err != nil {
			fmt.Fprintf(os.Stderr, "[eternit] ERRORE su %s: %v\n", mp, err)
			errs = append(errs, err)
		}
	}

	syscall.Sync()

	if len(errs) > 0 {
		return fmt.Errorf("eternit: decontaminazione incompleta per %s (%d errori)", cleanWorkDir, len(errs))
	}

	fmt.Fprintf(os.Stderr, "[eternit] Area messa in sicurezza: %s\n", cleanWorkDir)
	return nil
}

// EternitGuard intercetta i segnali di interruzione (SIGINT, SIGTERM, SIGHUP)
// e garantisce che EternitDecontaminate venga eseguita una sola volta sia su
// uscita normale/errore/panic (tramite defer Close()) sia su kill/Ctrl+C.
type EternitGuard struct {
	workDir string
	sigCh   chan os.Signal
	doneCh  chan struct{}
	once    sync.Once
	mu      sync.Mutex
	lastErr error
}

// StartEternitGuard attiva immediatamente la sentinella sui segnali per workDir.
// Uso tipico:
//
//	guard, err := system.StartEternitGuard(workDir)
//	if err != nil { return err }
//	defer guard.Close()
func StartEternitGuard(workDir string) (*EternitGuard, error) {
	cleanWorkDir, err := ValidateWorkDir(workDir)
	if err != nil {
		return nil, err
	}

	g := &EternitGuard{
		workDir: cleanWorkDir,
		sigCh:   make(chan os.Signal, 1),
		doneCh:  make(chan struct{}),
	}

	signal.Notify(g.sigCh, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)

	go func() {
		select {
		case sig := <-g.sigCh:
			fmt.Fprintf(os.Stderr, "\n[eternit] Ricevuto segnale %v: avvio smontaggio di emergenza su %s...\n", sig, g.workDir)
			_ = g.teardown()
			// Termina con exit code convenzionale 128 + signal
			code := 130
			if s, ok := sig.(syscall.Signal); ok {
				code = 128 + int(s)
			}
			os.Exit(code)
		case <-g.doneCh:
			return
		}
	}()

	return g, nil
}

func (g *EternitGuard) teardown() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.once.Do(func() {
		signal.Stop(g.sigCh)
		close(g.doneCh)
		g.lastErr = EternitDecontaminate(g.workDir)
	})
	return g.lastErr
}

// Close disarma il listener dei segnali ed esegue la decontaminazione finale (idempotente).
func (g *EternitGuard) Close() error {
	return g.teardown()
}
