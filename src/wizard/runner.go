package wizard

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const maxRunnerLogLines = 4000

type postRunHook int

const (
	hookNone postRunHook = iota
	hookReloadConfig
	hookReloadChef
	hookReloadAll
)

// CommandSpec descrive un comando esterno (`eggs` o `chef`) da confermare ed eseguire via os/exec.
type CommandSpec struct {
	Title          string
	Binary         string // "eggs" oppure "chef" (risolto dal PATH)
	Args           []string
	NeedsRoot      bool
	InteractiveTTY bool // true per TUI figlie full-screen (es. `eggs sysinstall krill`)
	StdinData      string
	RedactedNote   string
	OnSuccess      postRunHook
}

// ResolvedCommand rappresenta l'invocazione effettiva pronta per os/exec (incluso eventuale sudo/pkexec).
type ResolvedCommand struct {
	Spec        CommandSpec
	ExecPath    string
	ExecArgs    []string
	DisplayLine string
	ElevatedVia string // "", "sudo", "pkexec"
}

type runnerStage int

const (
	runnerIdle runnerStage = iota
	runnerConfirming
	runnerRunning
	runnerFinished
)

// LogEntry rappresenta una singola riga catturata in streaming da stdout o stderr.
type LogEntry struct {
	Text     string
	IsStderr bool
}

type runnerLogMsg struct {
	entry LogEntry
}

type runnerExitMsg struct {
	exitCode int
	duration time.Duration
	err      error
}

type sudoPreAuthDoneMsg struct {
	cmd ResolvedCommand
	err error
}

type interactiveExecDoneMsg struct {
	cmd      ResolvedCommand
	duration time.Duration
	err      error
}

type processHandle struct {
	mu   sync.Mutex
	proc *os.Process
}

func (h *processHandle) set(p *os.Process) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.proc = p
	h.mu.Unlock()
}

func (h *processHandle) interrupt() {
	if h == nil {
		return
	}
	h.mu.Lock()
	p := h.proc
	h.mu.Unlock()
	if p != nil {
		_ = p.Signal(syscall.SIGINT)
	}
}

// RunnerState gestisce conferma, streaming stdout/stderr in tempo reale, scroll ed exit code.
type RunnerState struct {
	stage         runnerStage
	pending       ResolvedCommand
	confirmChoice int // 0 = Esegui, 1 = Annulla
	returnView    ViewID

	active     ResolvedCommand
	startedAt  time.Time
	duration   time.Duration
	exitCode   int
	runErr     error
	logs       []LogEntry
	scrollTop  int
	autoFollow bool
	msgCh      chan tea.Msg
	spinner    spinner.Model
	proc       *processHandle
}

func newRunnerState() RunnerState {
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = styleCyan
	return RunnerState{
		stage:      runnerIdle,
		autoFollow: true,
		spinner:    sp,
		proc:       &processHandle{},
	}
}

// ResolveInvocation risolve il binario nel PATH, applica `sudo` o `pkexec` solo se richiesto
// e costruisce la stringa CLI in chiaro da mostrare all'utente.
func ResolveInvocation(spec CommandSpec, sys SystemStatus) (ResolvedCommand, error) {
	var binPath string
	displayBin := spec.Binary

	switch spec.Binary {
	case "eggs":
		if !sys.EggsFound || sys.EggsPath == "" {
			return ResolvedCommand{}, fmt.Errorf("il binario 'eggs' non è presente nel PATH")
		}
		binPath = sys.EggsPath
	case "chef":
		if !sys.ChefFound || sys.ChefPath == "" {
			return ResolvedCommand{}, fmt.Errorf("il binario 'chef' non è installato nel PATH")
		}
		binPath = sys.ChefPath
	default:
		p, err := exec.LookPath(spec.Binary)
		if err != nil {
			return ResolvedCommand{}, fmt.Errorf("binario %q non trovato nel PATH", spec.Binary)
		}
		binPath = p
	}

	if !spec.NeedsRoot || sys.EUID == 0 {
		return ResolvedCommand{
			Spec:        spec,
			ExecPath:    binPath,
			ExecArgs:    append([]string(nil), spec.Args...),
			DisplayLine: FormatCommandLine(displayBin, spec.Args),
		}, nil
	}

	switch sys.Elevator {
	case "sudo":
		sudoPath, err := exec.LookPath("sudo")
		if err != nil {
			sudoPath = "sudo"
		}
		execArgs := append([]string{binPath}, spec.Args...)
		dispArgs := append([]string{displayBin}, spec.Args...)
		return ResolvedCommand{
			Spec:        spec,
			ExecPath:    sudoPath,
			ExecArgs:    execArgs,
			DisplayLine: FormatCommandLine("sudo", dispArgs),
			ElevatedVia: "sudo",
		}, nil

	case "pkexec":
		pkPath, err := exec.LookPath("pkexec")
		if err != nil {
			pkPath = "pkexec"
		}
		execArgs := append([]string{binPath}, spec.Args...)
		dispArgs := append([]string{displayBin}, spec.Args...)
		return ResolvedCommand{
			Spec:        spec,
			ExecPath:    pkPath,
			ExecArgs:    execArgs,
			DisplayLine: FormatCommandLine("pkexec", dispArgs),
			ElevatedVia: "pkexec",
		}, nil

	default:
		return ResolvedCommand{}, fmt.Errorf("questo comando richiede privilegi di root, ma né 'sudo' né 'pkexec' sono disponibili nel PATH")
	}
}

// PreviewCommandLine genera l'anteprima in chiaro del comando CLI (con eventuale sudo/pkexec)
// anche quando il binario non è ancora stato eseguito.
func PreviewCommandLine(spec CommandSpec, sys SystemStatus) string {
	args := spec.Args
	if spec.NeedsRoot && sys.EUID != 0 {
		elev := sys.Elevator
		if elev == "" || elev == "none" {
			elev = "sudo"
		}
		return FormatCommandLine(elev, append([]string{spec.Binary}, args...))
	}
	return FormatCommandLine(spec.Binary, args)
}

// FormatCommandLine formatta un comando e i suoi argomenti con quoting shell leggibile e sicuro.
func FormatCommandLine(bin string, args []string) string {
	parts := make([]string, 0, 1+len(args))
	parts = append(parts, shellQuote(bin))
	for _, a := range args {
		parts = append(parts, shellQuote(a))
	}
	return strings.Join(parts, " ")
}

func shellQuote(s string) string {
	if s == "" {
		return `""`
	}
	safe := true
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.' || r == '/' || r == ':' || r == '=' || r == ',' || r == '+') {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (m *Model) requestCommand(spec CommandSpec) tea.Cmd {
	resolved, err := ResolveInvocation(spec, m.sys)
	if err != nil {
		m.bannerErr = err.Error()
		return nil
	}
	m.bannerErr = ""
	m.runner.returnView = m.activeView
	m.runner.pending = resolved
	m.runner.confirmChoice = 0
	m.runner.stage = runnerConfirming
	return nil
}

func (m *Model) launchConfirmedCommand(rc ResolvedCommand) tea.Cmd {
	m.activeView = ViewLogs
	m.runner.active = rc
	m.runner.startedAt = time.Now()
	m.runner.duration = 0
	m.runner.exitCode = 0
	m.runner.runErr = nil
	m.runner.logs = []LogEntry{
		{Text: fmt.Sprintf("$ %s", rc.DisplayLine)},
	}
	if rc.Spec.RedactedNote != "" {
		m.runner.logs = append(m.runner.logs, LogEntry{Text: "# " + rc.Spec.RedactedNote})
	}
	m.runner.scrollTop = 0
	m.runner.autoFollow = true
	m.runner.stage = runnerRunning

	// 1. Handoff diretto del terminale per TUI interattive full-screen (es. Krill TUI)
	if rc.Spec.InteractiveTTY {
		start := time.Now()
		c := exec.Command(rc.ExecPath, rc.ExecArgs...)
		return tea.ExecProcess(c, func(err error) tea.Msg {
			return interactiveExecDoneMsg{
				cmd:      rc,
				duration: time.Since(start),
				err:      err,
			}
		})
	}

	// 2. Se serve `sudo` e il ticket non è in cache, autentica in modo pulito sul TTY prima dello streaming
	if rc.ElevatedVia == "sudo" && sudoNeedsPasswordPrompt(rc.ExecPath) {
		authCmd := exec.Command(rc.ExecPath, "-v")
		return tea.ExecProcess(authCmd, func(err error) tea.Msg {
			return sudoPreAuthDoneMsg{cmd: rc, err: err}
		})
	}

	return m.startStreamingProcess(rc)
}

func sudoNeedsPasswordPrompt(sudoPath string) bool {
	c := exec.Command(sudoPath, "-n", "true")
	return c.Run() != nil
}

func (m *Model) startStreamingProcess(rc ResolvedCommand) tea.Cmd {
	ch := make(chan tea.Msg, 256)
	m.runner.msgCh = ch

	if m.runner.proc == nil {
		m.runner.proc = &processHandle{}
	}
	procHolder := m.runner.proc

	go func() {
		defer close(ch)
		start := time.Now()
		cmd := exec.Command(rc.ExecPath, rc.ExecArgs...)
		if rc.Spec.StdinData != "" {
			cmd.Stdin = strings.NewReader(rc.Spec.StdinData)
		}

		stdoutPipe, err := cmd.StdoutPipe()
		if err != nil {
			ch <- runnerExitMsg{exitCode: 1, duration: time.Since(start), err: err}
			return
		}
		stderrPipe, err := cmd.StderrPipe()
		if err != nil {
			ch <- runnerExitMsg{exitCode: 1, duration: time.Since(start), err: err}
			return
		}

		if err := cmd.Start(); err != nil {
			ch <- runnerExitMsg{exitCode: 127, duration: time.Since(start), err: err}
			return
		}

		procHolder.set(cmd.Process)
		defer procHolder.set(nil)

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			streamLines(stdoutPipe, false, ch)
		}()
		go func() {
			defer wg.Done()
			streamLines(stderrPipe, true, ch)
		}()

		wg.Wait()
		waitErr := cmd.Wait()
		code := extractExitCode(waitErr)
		ch <- runnerExitMsg{
			exitCode: code,
			duration: time.Since(start),
			err:      waitErr,
		}
	}()

	return tea.Batch(m.runner.spinner.Tick, waitForRunnerMsg(ch))
}

func (r *RunnerState) interruptProcess() {
	if r.proc != nil {
		r.proc.interrupt()
	}
}

// streamLines legge sia righe terminate da '\n' sia avanzamenti su '\r' (es. mksquashfs/xorriso)
// inviandoli subito in tempo reale al pannello di log.
func streamLines(rd io.Reader, isStderr bool, ch chan<- tea.Msg) {
	buf := make([]byte, 2048)
	var line strings.Builder

	emit := func() {
		txt := strings.TrimRight(line.String(), "\r\n")
		line.Reset()
		txt = stripANSICodes(txt)
		if strings.TrimSpace(txt) == "" {
			return
		}
		ch <- runnerLogMsg{entry: LogEntry{Text: txt, IsStderr: isStderr}}
	}

	for {
		n, err := rd.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			for _, b := range chunk {
				if b == '\n' || b == '\r' {
					if line.Len() > 0 {
						emit()
					}
				} else {
					line.WriteByte(b)
				}
			}
		}
		if err != nil {
			if line.Len() > 0 {
				emit()
			}
			return
		}
	}
}

func stripANSICodes(s string) string {
	if !strings.ContainsRune(s, '\x1b') {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	inEsc := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !inEsc {
			if c == '\x1b' {
				inEsc = true
				continue
			}
			out.WriteByte(c)
			continue
		}
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
			inEsc = false
		}
	}
	return out.String()
}

func extractExitCode(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	return 1
}

func waitForRunnerMsg(ch <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		return msg
	}
}

func (r *RunnerState) appendLog(entry LogEntry, viewHeight int) {
	r.logs = append(r.logs, entry)
	if len(r.logs) > maxRunnerLogLines {
		excess := len(r.logs) - maxRunnerLogLines
		r.logs = append([]LogEntry(nil), r.logs[excess:]...)
		if r.scrollTop >= excess {
			r.scrollTop -= excess
		} else {
			r.scrollTop = 0
		}
	}
	if r.autoFollow {
		r.scrollToBottom(viewHeight)
	}
}

func (r *RunnerState) scrollToBottom(viewHeight int) {
	if viewHeight <= 0 {
		viewHeight = 12
	}
	maxTop := len(r.logs) - viewHeight
	if maxTop < 0 {
		maxTop = 0
	}
	r.scrollTop = maxTop
}

func (m Model) updateConfirmModal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "left", "right", "tab", "shift+tab", "h", "l":
		m.runner.confirmChoice = 1 - m.runner.confirmChoice
		return m, nil
	case "y", "Y", "s", "S":
		rc := m.runner.pending
		return m, m.launchConfirmedCommand(rc)
	case "n", "N", "esc":
		m.runner.stage = runnerIdle
		return m, nil
	case "enter":
		if m.runner.confirmChoice == 0 {
			rc := m.runner.pending
			return m, m.launchConfirmedCommand(rc)
		}
		m.runner.stage = runnerIdle
		return m, nil
	}
	return m, nil
}

func (m Model) updateLogsView(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	vh := m.logViewportHeight()
	maxTop := len(m.runner.logs) - vh
	if maxTop < 0 {
		maxTop = 0
	}

	switch msg.String() {
	case "up", "k":
		if m.runner.scrollTop > 0 {
			m.runner.scrollTop--
			m.runner.autoFollow = false
		}
	case "down", "j":
		if m.runner.scrollTop < maxTop {
			m.runner.scrollTop++
		}
		if m.runner.scrollTop >= maxTop {
			m.runner.autoFollow = true
		}
	case "pgup", "ctrl+u":
		step := vh / 2
		if step < 1 {
			step = 5
		}
		m.runner.scrollTop -= step
		if m.runner.scrollTop < 0 {
			m.runner.scrollTop = 0
		}
		m.runner.autoFollow = false
	case "pgdown", "ctrl+d":
		step := vh / 2
		if step < 1 {
			step = 5
		}
		m.runner.scrollTop += step
		if m.runner.scrollTop >= maxTop {
			m.runner.scrollTop = maxTop
			m.runner.autoFollow = true
		}
	case "home", "g":
		m.runner.scrollTop = 0
		m.runner.autoFollow = false
	case "end", "G":
		m.runner.scrollTop = maxTop
		m.runner.autoFollow = true
	case "ctrl+x":
		if m.runner.stage == runnerRunning {
			m.runner.appendLog(LogEntry{Text: "==> Invio SIGINT al processo in esecuzione...", IsStderr: true}, vh)
			m.runner.interruptProcess()
		}
	case "esc", "b", "enter":
		if m.runner.stage != runnerRunning {
			target := m.runner.returnView
			if target == ViewLogs {
				target = ViewProduce
			}
			m.activeView = target
		}
	}
	return m, nil
}

func (m Model) logViewportHeight() int {
	h := m.termHeight - 14
	if h < 8 {
		h = 8
	}
	return h
}

func (m Model) renderConfirmModal(width int) string {
	rc := m.runner.pending
	var lines []string
	lines = append(lines, styleTitle.Render("CONFERMA ESECUZIONE COMANDO ESTERNO"))
	lines = append(lines, fmt.Sprintf("Operazione: %s", styleBold.Render(rc.Spec.Title)))
	lines = append(lines, "")
	lines = append(lines, styleDim.Render("Comando CLI che verrà eseguito:"))
	lines = append(lines, styleCmdBox.Width(maxInt(44, width-8)).Render(styleCyan.Bold(true).Render(rc.DisplayLine)))

	if rc.Spec.RedactedNote != "" {
		lines = append(lines, styleDim.Render("Nota: "+rc.Spec.RedactedNote))
	}
	if rc.ElevatedVia != "" {
		lines = append(lines, styleWarn.Render(fmt.Sprintf("Elevazione privilegi attiva tramite '%s'.", rc.ElevatedVia)))
	} else if !rc.Spec.NeedsRoot {
		lines = append(lines, styleGreen.Render("Nessun privilegio di root richiesto per questa operazione."))
	}
	if rc.Spec.InteractiveTTY {
		lines = append(lines, styleDim.Render("Il terminale verrà ceduto temporaneamente alla TUI/GUI esterna e ripristinato al termine."))
	}

	btnRun := styleButtonIdle.Render("  Esegui Comando  ")
	btnCancel := styleButtonIdle.Render("  Annulla  ")
	if m.runner.confirmChoice == 0 {
		btnRun = styleButtonActive.Render("▶ Esegui Comando ◀")
	} else {
		btnCancel = styleButtonActive.Render("▶ Annulla ◀")
	}
	lines = append(lines, "", lipgloss.JoinHorizontal(lipgloss.Center, btnRun, "   ", btnCancel))
	lines = append(lines, styleDim.Render("←/→ scegli · Enter conferma · Y esegui subito · Esc/N annulla"))

	return styleModalBox.Width(width).Render(lipgloss.JoinVertical(lipgloss.Left, lines...))
}

func (m Model) renderLogsView(width int) string {
	vh := m.logViewportHeight()
	innerW := maxInt(48, width-6)

	var statusBadge string
	switch m.runner.stage {
	case runnerRunning:
		elapsed := time.Since(m.runner.startedAt).Round(100 * time.Millisecond)
		statusBadge = styleCyan.Bold(true).Render(fmt.Sprintf("%s IN ESECUZIONE (%s)", m.runner.spinner.View(), elapsed))
	case runnerFinished:
		if m.runner.exitCode == 0 && m.runner.runErr == nil {
			statusBadge = styleGreen.Bold(true).Render(fmt.Sprintf("✓ COMPLETATO (exit 0 · %s)", m.runner.duration.Round(10*time.Millisecond)))
		} else {
			statusBadge = styleErr.Render(fmt.Sprintf("✗ TERMINATO CON ERRORE (exit %d · %s)", m.runner.exitCode, m.runner.duration.Round(10*time.Millisecond)))
		}
	default:
		statusBadge = styleDim.Render("Nessun comando eseguito in questa sessione")
	}

	headerTitle := "PANNELLO LOG & STREAMING COMANDI"
	if m.runner.active.Spec.Title != "" {
		headerTitle = fmt.Sprintf("LOG: %s", strings.ToUpper(m.runner.active.Spec.Title))
	}
	head := fmt.Sprintf("%s   %s", styleSection.Render(headerTitle), statusBadge)

	cmdLine := ""
	if m.runner.active.DisplayLine != "" {
		cmdLine = styleDim.Render("CLI: ") + styleCyan.Render(m.runner.active.DisplayLine)
	}

	var visible []string
	total := len(m.runner.logs)
	if total == 0 {
		visible = append(visible, styleDim.Render("  Avvia un'azione dalle schede Produce, Install, Chef o Config per seguire qui stdout/stderr in tempo reale."))
	} else {
		start := m.runner.scrollTop
		if start < 0 {
			start = 0
		}
		if start > total {
			start = total
		}
		end := start + vh
		if end > total {
			end = total
		}
		for _, entry := range m.runner.logs[start:end] {
			txt := truncateLine(entry.Text, innerW)
			switch {
			case strings.HasPrefix(txt, "$ "):
				visible = append(visible, styleCyan.Bold(true).Render(txt))
			case entry.IsStderr:
				visible = append(visible, styleWarn.Render(txt))
			case strings.HasPrefix(txt, "==>"):
				visible = append(visible, styleGreen.Render(txt))
			default:
				visible = append(visible, txt)
			}
		}
	}
	for len(visible) < vh {
		visible = append(visible, "")
	}

	logBox := styleCmdBox.Width(width - 4).Render(strings.Join(visible, "\n"))

	scrollInfo := fmt.Sprintf("Righe: %d · Follow: %v", total, m.runner.autoFollow)
	var help string
	if m.runner.stage == runnerRunning {
		help = fmt.Sprintf("%s   |   ↑/↓/PgUp/PgDn/Home/End scorri log · Ctrl+X interrompi (SIGINT)", scrollInfo)
	} else {
		help = fmt.Sprintf("%s   |   ↑/↓/PgUp/PgDn scorri log · Enter/Esc torna alla vista precedente", scrollInfo)
	}

	parts := []string{head}
	if cmdLine != "" {
		parts = append(parts, cmdLine)
	}
	parts = append(parts, logBox, styleDim.Render(help))
	return stylePanelBox.Width(width).Render(lipgloss.JoinVertical(lipgloss.Left, parts...))
}
