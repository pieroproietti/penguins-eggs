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

// CommandSpec descrive un comando `eggs` da eseguire via os/exec.
type CommandSpec struct {
	Title     string
	Binary    string // "eggs" (default)
	Args      []string
	NeedsRoot bool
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

// RunnerState gestisce l'esecuzione diretta e lo streaming stdout/stderr in tempo reale nel viewport.
type RunnerState struct {
	stage      runnerStage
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

	vp := viewport.New(72, 7)
	st := RunnerState{
		stage:      runnerIdle,
		autoFollow: true,
		spinner:    sp,
		viewport:   vp,
		vpWidth:    72,
		vpHeight:   7,
		proc:       &processHandle{},
	}
	st.refreshViewportContent()
	return st
}

func (r *RunnerState) syncViewportSize(width, height int) {
	if width < 40 {
		width = 40
	}
	if height < 5 {
		height = 5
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
		r.viewport.SetContent(wizDim.Render("Pronto. Premi Invio su [ Produce ISO ] per avviare la creazione della live ISO."))
		return
	}

	rendered := make([]string, 0, len(r.logs))
	for _, entry := range r.logs {
		txt := truncateLine(entry.Text, w)
		switch {
		case strings.HasPrefix(txt, "$ "):
			rendered = append(rendered, wizCyan.Bold(true).Render(txt))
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

// ResolveInvocation risolve esclusivamente l'eseguibile `eggs` nel PATH, applica `sudo` o `pkexec`
// quando richiesto e costruisce la stringa CLI in chiaro da mostrare all'utente.
func ResolveInvocation(spec CommandSpec, sys SystemStatus) (ResolvedCommand, error) {
	targetBin := strings.TrimSpace(spec.Binary)
	if targetBin == "" {
		targetBin = "eggs"
		spec.Binary = "eggs"
	}
	if targetBin != "eggs" {
		return ResolvedCommand{}, fmt.Errorf("wizard supporta esclusivamente il binario 'eggs' (richiesto: %q)", targetBin)
	}
	if !sys.EggsFound || sys.EggsPath == "" {
		return ResolvedCommand{}, fmt.Errorf("il binario 'eggs' non è presente nel PATH")
	}

	binPath := sys.EggsPath
	displayBin := "eggs"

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

// PreviewCommandLine genera l'anteprima in chiaro del comando CLI `eggs` (con eventuale sudo/pkexec).
func PreviewCommandLine(spec CommandSpec, sys SystemStatus) string {
	bin := strings.TrimSpace(spec.Binary)
	if bin == "" {
		bin = "eggs"
	}
	args := spec.Args
	if spec.NeedsRoot && sys.EUID != 0 {
		elev := sys.Elevator
		if elev == "" || elev == "none" {
			elev = "sudo"
		}
		return FormatCommandLine(elev, append([]string{bin}, args...))
	}
	return FormatCommandLine(bin, args)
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

func (m *Model) launchCommand(spec CommandSpec) tea.Cmd {
	resolved, err := ResolveInvocation(spec, m.sys)
	if err != nil {
		m.bannerErr = err.Error()
		return nil
	}
	m.bannerErr = ""
	m.prefixInput.Blur()

	m.runner.active = resolved
	m.runner.startedAt = time.Now()
	m.runner.duration = 0
	m.runner.exitCode = 0
	m.runner.runErr = nil
	m.runner.logs = []LogEntry{
		{Text: fmt.Sprintf("$ %s", resolved.DisplayLine)},
	}
	m.runner.autoFollow = true
	m.runner.stage = runnerRunning
	m.runner.syncViewportSize(m.innerWidth(), m.logViewportHeight())
	m.runner.refreshViewportContent()

	// Se serve `sudo` e il ticket non è in cache, autentica sul TTY prima di avviare lo streaming.
	if resolved.ElevatedVia == "sudo" && sudoNeedsPasswordPrompt(resolved.ExecPath) {
		authCmd := exec.Command(resolved.ExecPath, "-v")
		return tea.ExecProcess(authCmd, func(err error) tea.Msg {
			return sudoPreAuthDoneMsg{cmd: resolved, err: err}
		})
	}

	return m.startStreamingProcess(resolved)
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

func (r *RunnerState) scrollByKey(key string, allowLineKeys bool) bool {
	switch key {
	case "pgup", "ctrl+u":
		r.viewport.HalfViewUp()
		r.autoFollow = r.viewport.AtBottom()
		return true
	case "pgdown", "ctrl+d":
		r.viewport.HalfViewDown()
		r.autoFollow = r.viewport.AtBottom()
		return true
	case "up", "k":
		if allowLineKeys {
			r.viewport.LineUp(1)
			r.autoFollow = r.viewport.AtBottom()
			return true
		}
	case "down", "j":
		if allowLineKeys {
			r.viewport.LineDown(1)
			r.autoFollow = r.viewport.AtBottom()
			return true
		}
	case "home", "g":
		if allowLineKeys {
			r.viewport.GotoTop()
			r.autoFollow = r.viewport.AtBottom()
			return true
		}
	case "end", "G":
		if allowLineKeys {
			r.viewport.GotoBottom()
			r.autoFollow = true
			return true
		}
	}
	return false
}

func (m Model) logViewportHeight() int {
	h := m.termHeight - 19
	if h < 5 {
		h = 5
	}
	return h
}

func (m Model) renderOutputPanel() string {
	innerW := m.innerWidth()
	ruleChar := "─"
	okIcon, failIcon := "✓", "✗"
	if isBasicTTY() {
		ruleChar = "-"
		okIcon, failIcon = "*", "X"
	}

	var statusLine string
	switch m.runner.stage {
	case runnerRunning:
		elapsed := time.Since(m.runner.startedAt).Round(100 * time.Millisecond)
		statusLine = fmt.Sprintf("%s %s",
			wizCyan.Render(fmt.Sprintf("In esecuzione (%s)", elapsed)),
			m.runner.spinner.View(),
		)
	case runnerFinished:
		dur := m.runner.duration.Round(10 * time.Millisecond)
		if m.runner.exitCode == 0 && m.runner.runErr == nil {
			statusLine = fmt.Sprintf("%s %s",
				wizGreen.Bold(true).Render(fmt.Sprintf("Completato (exit 0 · %s)", dur)),
				wizGreen.Bold(true).Render(okIcon),
			)
		} else {
			statusLine = fmt.Sprintf("%s %s",
				wizRedBanner.Render(fmt.Sprintf(" Errore (exit %d · %s) ", m.runner.exitCode, dur)),
				wizRedText.Render(failIcon),
			)
		}
	default:
		statusLine = wizDim.Render("In attesa")
	}

	header := fmt.Sprintf("%s — %s", wizCyan.Bold(true).Render("Output live (stdout / stderr)"), statusLine)
	if len(m.runner.logs) > 0 {
		pct := int(m.runner.viewport.ScrollPercent() * 100)
		header += wizDim.Render(fmt.Sprintf(" · %d righe (%d%%)", len(m.runner.logs), pct))
	}

	rule := wizDim.Render(strings.Repeat(ruleChar, innerW))
	return lipgloss.JoinVertical(lipgloss.Left, rule, header, m.runner.viewport.View())
}
