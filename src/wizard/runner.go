package wizard

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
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

// CommandSpec describes an `eggs` command to execute via os/exec.
type CommandSpec struct {
	Title             string
	Binary            string   // "eggs" (default)
	Args              []string // Public CLI arguments shown in preview
	ExecOnlyArgs      []string // Internal execution flags (e.g. --luks-passphrase-stdin, --abort-on-stdin-eof)
	StdinPayload      string   // Optional initial stdin data (e.g. LUKS passphrase line)
	KeepStdinLifeline bool     // Keep stdin pipe open during run so closing it on Ctrl+X triggers root self-SIGINT
	NeedsRoot         bool
}

// ResolvedCommand represents the resolved invocation ready for os/exec (including sudo/pkexec if needed).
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

// LogEntry represents a single line captured in real time from stdout or stderr.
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
	mu          sync.Mutex
	proc        *os.Process
	elevatedVia string
	elevBinPath string
	stdinPipe   io.Closer
	cancelCh    chan struct{}
	cancelOnce  sync.Once
}

func (h *processHandle) attach(p *os.Process, elevatedVia, elevBinPath string, stdinPipe io.Closer, cancelCh chan struct{}) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.proc = p
	h.elevatedVia = elevatedVia
	h.elevBinPath = elevBinPath
	h.stdinPipe = stdinPipe
	h.cancelCh = cancelCh
	h.cancelOnce = sync.Once{}
	h.mu.Unlock()
}

func (h *processHandle) clear() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.stdinPipe != nil {
		_ = h.stdinPipe.Close()
		h.stdinPipe = nil
	}
	h.proc = nil
	h.elevatedVia = ""
	h.elevBinPath = ""
	h.mu.Unlock()
}

func (h *processHandle) closeCancel() {
	if h == nil {
		return
	}
	h.mu.Lock()
	ch := h.cancelCh
	h.mu.Unlock()
	if ch != nil {
		h.cancelOnce.Do(func() {
			close(ch)
		})
	}
}

// interrupt terminates the active child process group reliably across unprivileged, sudo, and pkexec runs:
//  1. closes the stdin lifeline pipe so root `eggs --abort-on-stdin-eof` self-delivers SIGINT to its process group
//     (works even under pkexec or after sudo's credential cache expires);
//  2. sends SIGINT directly to the dedicated process group (-pid) and process (pid);
//  3. when direct signaling returns EPERM (elevated setuid sudo/pkexec child), falls back to `sudo -n kill -INT`
//     targeting both the process group (-pid) and immediate PID.
func (h *processHandle) interrupt() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	p := h.proc
	elevVia := h.elevatedVia
	elevBin := h.elevBinPath
	stdin := h.stdinPipe
	h.stdinPipe = nil
	h.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	if p == nil {
		return nil
	}

	pid := p.Pid
	sendGroupSignal := func(sig syscall.Signal, sigName string) error {
		pgErr := syscall.Kill(-pid, sig)
		if pgErr == nil || errors.Is(pgErr, syscall.ESRCH) {
			return nil
		}
		sigErr := p.Signal(sig)
		if sigErr == nil || errors.Is(sigErr, os.ErrProcessDone) || errors.Is(sigErr, syscall.ESRCH) {
			return nil
		}
		if (errors.Is(pgErr, syscall.EPERM) || errors.Is(sigErr, syscall.EPERM)) && elevVia == "sudo" {
			sudoBin := elevBin
			if sudoBin == "" {
				if resolved, err := exec.LookPath("sudo"); err == nil {
					sudoBin = resolved
				} else {
					sudoBin = "sudo"
				}
			}
			pidStr := strconv.Itoa(pid)
			if err := exec.Command(sudoBin, "-n", "kill", "-"+sigName, "--", "-"+pidStr).Run(); err == nil {
				return nil
			}
			if err := exec.Command(sudoBin, "-n", "kill", "-"+sigName, pidStr).Run(); err == nil {
				return nil
			}
		}
		return pgErr
	}

	firstErr := sendGroupSignal(syscall.SIGINT, "INT")

	// POSIX non-interactive /bin/sh scripts set SIG_IGN on SIGINT for backgrounded (`&`) children
	// (e.g. inside initramfs hooks), keeping stdout/stderr pipes open after the parent exits.
	// Escalate to SIGTERM on the process group after a brief grace window so Eternit finishes SIGINT cleanup first.
	go func() {
		time.Sleep(300 * time.Millisecond)
		if syscall.Kill(-pid, 0) == nil || errors.Is(syscall.Kill(-pid, 0), syscall.EPERM) {
			_ = sendGroupSignal(syscall.SIGTERM, "TERM")
		}
	}()

	if firstErr == nil || stdin != nil {
		return nil
	}
	return firstErr
}

// RunnerState manages direct process execution and real-time stdout/stderr streaming in the viewport.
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
		r.viewport.SetContent(wizDim.Render("Ready. Press Enter on [ Produce ISO ] to start building the live ISO."))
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

// ResolveInvocation resolves exclusively the `eggs` executable in PATH, applies `sudo` or `pkexec`
// when required, and builds the human-readable CLI preview string.
func ResolveInvocation(spec CommandSpec, sys SystemStatus) (ResolvedCommand, error) {
	targetBin := strings.TrimSpace(spec.Binary)
	if targetBin == "" {
		targetBin = "eggs"
		spec.Binary = "eggs"
	}
	if targetBin != "eggs" {
		return ResolvedCommand{}, fmt.Errorf("wizard only supports the 'eggs' binary (requested: %q)", targetBin)
	}
	if !sys.EggsFound || sys.EggsPath == "" {
		return ResolvedCommand{}, fmt.Errorf("'eggs' binary was not found in PATH")
	}

	binPath := sys.EggsPath
	displayBin := "eggs"
	fullExecArgs := make([]string, 0, len(spec.Args)+len(spec.ExecOnlyArgs))
	fullExecArgs = append(fullExecArgs, spec.Args...)
	fullExecArgs = append(fullExecArgs, spec.ExecOnlyArgs...)

	if !spec.NeedsRoot || sys.EUID == 0 {
		return ResolvedCommand{
			Spec:        spec,
			ExecPath:    binPath,
			ExecArgs:    fullExecArgs,
			DisplayLine: FormatCommandLine(displayBin, spec.Args),
		}, nil
	}

	switch sys.Elevator {
	case "sudo":
		sudoPath, err := exec.LookPath("sudo")
		if err != nil {
			sudoPath = "sudo"
		}
		execArgs := append([]string{binPath}, fullExecArgs...)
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
		execArgs := append([]string{binPath}, fullExecArgs...)
		dispArgs := append([]string{displayBin}, spec.Args...)
		return ResolvedCommand{
			Spec:        spec,
			ExecPath:    pkPath,
			ExecArgs:    execArgs,
			DisplayLine: FormatCommandLine("pkexec", dispArgs),
			ElevatedVia: "pkexec",
		}, nil

	default:
		return ResolvedCommand{}, fmt.Errorf("this command requires root privileges, but neither 'sudo' nor 'pkexec' is available in PATH")
	}
}

// PreviewCommandLine generates a readable preview of the `eggs` CLI command (with sudo/pkexec if needed).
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

// FormatCommandLine formats a command and its arguments with safe, readable shell quoting.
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
	m.luksPassInput.Blur()
	m.luksConfirmInput.Blur()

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

	// If `sudo` is needed and credentials are not cached, authenticate on the TTY before starting streaming.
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
	cancelCh := make(chan struct{})
	m.runner.msgCh = ch

	if m.runner.proc == nil {
		m.runner.proc = &processHandle{}
	}
	procHolder := m.runner.proc

	go func() {
		defer close(ch)
		start := time.Now()
		cmd := exec.Command(rc.ExecPath, rc.ExecArgs...)
		// Place the process (and all descendants like mksquashfs/xorriso) in its own process group
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

		var stdinWriter io.WriteCloser
		if rc.Spec.StdinPayload != "" || rc.Spec.KeepStdinLifeline {
			var err error
			stdinWriter, err = cmd.StdinPipe()
			if err != nil {
				ch <- runnerExitMsg{exitCode: 1, duration: time.Since(start), err: err}
				return
			}
		}

		stdoutPipe, err := cmd.StdoutPipe()
		if err != nil {
			if stdinWriter != nil {
				_ = stdinWriter.Close()
			}
			ch <- runnerExitMsg{exitCode: 1, duration: time.Since(start), err: err}
			return
		}
		stderrPipe, err := cmd.StderrPipe()
		if err != nil {
			if stdinWriter != nil {
				_ = stdinWriter.Close()
			}
			ch <- runnerExitMsg{exitCode: 1, duration: time.Since(start), err: err}
			return
		}

		if err := cmd.Start(); err != nil {
			if stdinWriter != nil {
				_ = stdinWriter.Close()
			}
			ch <- runnerExitMsg{exitCode: 127, duration: time.Since(start), err: err}
			return
		}

		if stdinWriter != nil && rc.Spec.StdinPayload != "" {
			_, _ = io.WriteString(stdinWriter, rc.Spec.StdinPayload)
			if !rc.Spec.KeepStdinLifeline {
				_ = stdinWriter.Close()
				stdinWriter = nil
			}
		}

		var lifeline io.Closer
		if rc.Spec.KeepStdinLifeline && stdinWriter != nil {
			lifeline = stdinWriter
		}
		procHolder.attach(cmd.Process, rc.ElevatedVia, rc.ExecPath, lifeline, cancelCh)
		defer procHolder.clear()

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			streamLines(stdoutPipe, false, ch, cancelCh)
		}()
		go func() {
			defer wg.Done()
			streamLines(stderrPipe, true, ch, cancelCh)
		}()

		wg.Wait()
		waitErr := cmd.Wait()
		code := extractExitCode(waitErr)
		select {
		case ch <- runnerExitMsg{
			exitCode: code,
			duration: time.Since(start),
			err:      waitErr,
		}:
		case <-cancelCh:
		}
	}()

	return tea.Batch(m.runner.spinner.Tick, waitForRunnerMsg(ch))
}

func (r *RunnerState) interruptProcess() {
	if r.proc != nil {
		if err := r.proc.interrupt(); err != nil {
			r.appendLog(LogEntry{
				Text:     fmt.Sprintf("interrupt warning: %v", err),
				IsStderr: true,
			})
		}
	}
}

// streamLines reads both '\n'-terminated lines and '\r' progress updates (e.g. mksquashfs/xorriso),
// forwarding them in real time to the output viewport without blocking if canceled.
func streamLines(rd io.Reader, isStderr bool, ch chan<- tea.Msg, cancelCh <-chan struct{}) {
	buf := make([]byte, 2048)
	var line strings.Builder

	emit := func() bool {
		txt := strings.TrimRight(line.String(), "\r\n")
		line.Reset()
		txt = stripANSICodes(txt)
		if strings.TrimSpace(txt) == "" {
			return true
		}
		select {
		case ch <- runnerLogMsg{entry: LogEntry{Text: txt, IsStderr: isStderr}}:
			return true
		case <-cancelCh:
			return false
		}
	}

	for {
		n, err := rd.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			for _, b := range chunk {
				if b == '\n' || b == '\r' {
					if line.Len() > 0 {
						if !emit() {
							return
						}
					}
				} else {
					line.WriteByte(b)
				}
			}
		}
		if err != nil {
			if line.Len() > 0 {
				_ = emit()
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
			wizCyan.Render(fmt.Sprintf("Running (%s)", elapsed)),
			m.runner.spinner.View(),
		)
	case runnerFinished:
		dur := m.runner.duration.Round(10 * time.Millisecond)
		if m.runner.exitCode == 0 && m.runner.runErr == nil {
			statusLine = fmt.Sprintf("%s %s",
				wizGreen.Bold(true).Render(fmt.Sprintf("Completed (exit 0 · %s)", dur)),
				wizGreen.Bold(true).Render(okIcon),
			)
		} else {
			statusLine = fmt.Sprintf("%s %s",
				wizRedBanner.Render(fmt.Sprintf(" Error (exit %d · %s) ", m.runner.exitCode, dur)),
				wizRedText.Render(failIcon),
			)
		}
	default:
		statusLine = wizDim.Render("Idle")
	}

	header := fmt.Sprintf("%s — %s", wizCyan.Bold(true).Render("Live output (stdout / stderr)"), statusLine)
	if len(m.runner.logs) > 0 {
		pct := int(m.runner.viewport.ScrollPercent() * 100)
		header += wizDim.Render(fmt.Sprintf(" · %d lines (%d%%)", len(m.runner.logs), pct))
	}

	rule := wizDim.Render(strings.Repeat(ruleChar, innerW))
	return lipgloss.JoinVertical(lipgloss.Left, rule, header, m.runner.viewport.View())
}
