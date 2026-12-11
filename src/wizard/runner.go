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
	"github.com/charmbracelet/bubbles/viewport"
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

// RunnerState gestisce conferma, streaming stdout/stderr in tempo reale nel viewport Bubble Tea ed exit code.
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
	autoFollow bool
	msgCh      chan tea.Msg
	spinner    spinner.Model
	viewport   viewport.Model
	vpWidth    int
	vpHeight   int
	proc       *processHandle
}

func newRunnerState() RunnerState {
	sp := spinner.New()
	if isBasicTTY() {
		sp.Spinner = spinner.Line
	} else {
		sp.Spinner = spinner.Dot
	}
	sp.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("205"))

	vp := viewport.New(72, 10)
	st := RunnerState{
		stage:      runnerIdle,
		autoFollow: true,
		spinner:    sp,
		viewport:   vp,
		vpWidth:    72,
		vpHeight:   10,
		proc:       &processHandle{},
	}
	st.refreshViewportContent()
	return st
}

func (r *RunnerState) syncViewportSize(width, height int) {
	if width < 40 {
		width = 40
	}
	if height < 6 {
		height = 6
	}
	if r.vpWidth == width && r.vpHeight == height {
		return
	}
	r.vpWidth = width
	r.vpHeight = height
	r.viewport.Width = width
	r.viewport.Height = height
	r.refreshViewportContent()
}

func (r *RunnerState) refreshViewportContent() {
	w := r.vpWidth
	if w <= 0 {
		w = 72
	}
	if len(r.logs) == 0 {
		r.viewport.SetContent(wizDim.Render("Nessun output registrato. Avvia un comando da Produce, Install, Chef o Config."))
		return
	}

	rendered := make([]string, 0, len(r.logs))
	for _, entry := range r.logs {
		txt := truncateLine(entry.Text, w)
		switch {
		case strings.HasPrefix(txt, "$ "):
			rendered = append(rendered, wizCyan.Bold(true).Render(txt))
		case strings.HasPrefix(txt, "# "):
			rendered = append(rendered, wizDim.Render(txt))
		case entry.IsStderr:
			rendered = append(rendered, wizOrangeWarn.Render(txt))
		case strings.HasPrefix(txt, "==>"):
			rendered = append(rendered, wizGreen.Render(txt))
		default:
			rendered = append(rendered, txt)
		}
	}
	r.viewport.SetContent(strings.Join(rendered, "\n"))
	if r.autoFollow {
		r.viewport.GotoBottom()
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
	m.bannerInfo = ""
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
	m.runner.autoFollow = true
	m.runner.stage = runnerRunning
	m.runner.syncViewportSize(m.innerWidth()-2, m.logViewportHeight())
	m.runner.refreshViewportContent()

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
// inviandoli subito in tempo reale al viewport di output.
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

func (r *RunnerState) appendLog(entry LogEntry) {
	r.logs = append(r.logs, entry)
	if len(r.logs) > maxRunnerLogLines {
		excess := len(r.logs) - maxRunnerLogLines
		r.logs = append([]LogEntry(nil), r.logs[excess:]...)
	}
	r.refreshViewportContent()
}

func (m Model) updateConfirmModal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "left", "right", "up", "down", "tab", "shift+tab", "h", "l":
		m.runner.confirmChoice = 1 - m.runner.confirmChoice
		return m, nil
	case "y", "Y", "s", "S":
		rc := m.runner.pending
		return m, m.launchConfirmedCommand(rc)
	case "n", "N", "esc", "q":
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
	switch msg.String() {
	case "up", "k":
		m.runner.viewport.LineUp(1)
		m.runner.autoFollow = m.runner.viewport.AtBottom()
	case "down", "j":
		m.runner.viewport.LineDown(1)
		m.runner.autoFollow = m.runner.viewport.AtBottom()
	case "pgup", "ctrl+u":
		m.runner.viewport.HalfViewUp()
		m.runner.autoFollow = m.runner.viewport.AtBottom()
	case "pgdown", "ctrl+d":
		m.runner.viewport.HalfViewDown()
		m.runner.autoFollow = m.runner.viewport.AtBottom()
	case "home", "g":
		m.runner.viewport.GotoTop()
		m.runner.autoFollow = m.runner.viewport.AtBottom()
	case "end", "G":
		m.runner.viewport.GotoBottom()
		m.runner.autoFollow = true
	case "ctrl+x":
		if m.runner.stage == runnerRunning {
			m.runner.appendLog(LogEntry{Text: "==> Invio SIGINT al processo in esecuzione...", IsStderr: true})
			m.runner.interruptProcess()
		}
	case "esc", "enter":
		if m.runner.stage != runnerRunning {
			if m.runner.returnView != ViewLogs && m.runner.active.DisplayLine != "" {
				target := m.runner.returnView
				m.runner.returnView = ViewLogs
				return m.switchView(target)
			}
			if msg.String() == "esc" {
				m.quitting = true
				return m, tea.Quit
			}
		}
	case "q":
		if m.runner.stage != runnerRunning {
			m.quitting = true
			return m, tea.Quit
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

func (m Model) renderConfirmScreen() string {
	rc := m.runner.pending
	arrow := arrowMarker()

	var rows []string
	rows = append(rows, wizCyan.Bold(true).Render("CONFERMA ESECUZIONE COMANDO ESTERNO"))
	rows = append(rows, "")
	rows = append(rows, fmt.Sprintf("  %-14s: %s", "Operazione", wizGreen.Render(rc.Spec.Title)))
	rows = append(rows, fmt.Sprintf("  %-14s: %s", "Comando CLI", wizCyan.Bold(true).Render("$ "+rc.DisplayLine)))

	if rc.Spec.RedactedNote != "" {
		rows = append(rows, fmt.Sprintf("  %-14s: %s", "Sicurezza", wizDim.Render(rc.Spec.RedactedNote)))
	}
	if rc.ElevatedVia != "" {
		rows = append(rows, "", "  "+wizOrangeWarn.Render(fmt.Sprintf("(*) Privilegi di root richiesti: esecuzione tramite '%s'.", rc.ElevatedVia)))
	} else if !rc.Spec.NeedsRoot {
		rows = append(rows, "", "  "+wizGreen.Render("(*) Nessun privilegio di root richiesto per questa operazione."))
	}
	if rc.Spec.InteractiveTTY {
		rows = append(rows, "  "+wizDim.Render("Il controllo del terminale verrà ceduto alla TUI figlia e ripristinato al termine."))
	}

	var runOpt, cancelOpt string
	if m.runner.confirmChoice == 0 {
		runOpt = wizCyan.Bold(true).Render(arrow + "[ Sì, esegui comando ]")
		cancelOpt = wizDim.Render("  [ No, annulla e torna indietro ]")
	} else {
		runOpt = wizDim.Render("  [ Sì, esegui comando ]")
		cancelOpt = wizCyan.Bold(true).Render(arrow + "[ No, annulla e torna indietro ]")
	}

	rows = append(rows, "", fmt.Sprintf("  %s    %s", runOpt, cancelOpt))
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

func (m Model) renderLogsView() string {
	innerW := m.innerWidth()
	ruleChar := "─"
	if isBasicTTY() {
		ruleChar = "-"
	}
	okIcon, failIcon := "✓", "✗"
	if isBasicTTY() {
		okIcon, failIcon = "*", "X"
	}

	var statusLine string
	switch m.runner.stage {
	case runnerRunning:
		elapsed := time.Since(m.runner.startedAt).Round(100 * time.Millisecond)
		statusLine = fmt.Sprintf("Stato: %s %s",
			wizCyan.Render(fmt.Sprintf("In esecuzione (%s)", elapsed)),
			m.runner.spinner.View(),
		)
	case runnerFinished:
		dur := m.runner.duration.Round(10 * time.Millisecond)
		if m.runner.exitCode == 0 && m.runner.runErr == nil {
			statusLine = fmt.Sprintf("Stato: %s %s",
				wizGreen.Bold(true).Render(fmt.Sprintf("Completato con successo (exit 0 · %s)", dur)),
				wizGreen.Bold(true).Render(okIcon),
			)
		} else {
			statusLine = fmt.Sprintf("Stato: %s %s",
				wizRedBanner.Render(fmt.Sprintf(" Terminato con errore (exit %d · %s) ", m.runner.exitCode, dur)),
				wizRedText.Render(failIcon),
			)
		}
	default:
		statusLine = "Stato: " + wizDim.Render("In attesa (nessun comando eseguito in questa sessione)")
	}

	title := "Output esecuzione esterna (stdout / stderr)"
	if m.runner.active.Spec.Title != "" {
		title = m.runner.active.Spec.Title
	}

	var rows []string
	rows = append(rows, fmt.Sprintf("%s — %s", wizCyan.Bold(true).Render(title), statusLine))
	if m.runner.active.DisplayLine != "" {
		rows = append(rows, fmt.Sprintf("CLI:   %s", wizCyan.Render("$ "+m.runner.active.DisplayLine)))
	}
	rows = append(rows, wizDim.Render(strings.Repeat(ruleChar, innerW)))
	rows = append(rows, m.runner.viewport.View())
	rows = append(rows, wizDim.Render(strings.Repeat(ruleChar, innerW)))

	pct := int(m.runner.viewport.ScrollPercent() * 100)
	meta := wizDim.Render(fmt.Sprintf("Righe: %d · Scroll: %d%% · Auto-follow: %v",
		len(m.runner.logs), pct, m.runner.autoFollow))
	rows = append(rows, meta)

	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}
