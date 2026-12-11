package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-isatty"
)

type tuiOption struct {
	Label string
	Value string
}

var (
	tuiAccent   = lipgloss.NewStyle().Foreground(lipgloss.Color("#00FFFF"))
	tuiSelected = lipgloss.NewStyle().Foreground(lipgloss.Color("#00FFFF")).Bold(true)
	tuiTitle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#C59B27")).Bold(true)
	tuiError    = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF5555")).Bold(true)
	tuiDim      = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))

	sharedStdinReader *bufio.Reader
)

func getStdinReader() *bufio.Reader {
	if sharedStdinReader == nil {
		sharedStdinReader = bufio.NewReader(os.Stdin)
	}
	return sharedStdinReader
}

func isStdinTTY() bool {
	return isatty.IsTerminal(os.Stdin.Fd()) || isatty.IsCygwinTerminal(os.Stdin.Fd())
}

// --- SELECT ---

type selectModel struct {
	title    string
	options  []tuiOption
	cursor   int
	chosen   bool
	quitting bool
}

func (m selectModel) Init() tea.Cmd { return nil }

func (m selectModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "esc", "q":
			m.quitting = true
			return m, tea.Quit
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			} else {
				m.cursor = len(m.options) - 1
			}
		case "down", "j":
			if m.cursor < len(m.options)-1 {
				m.cursor++
			} else {
				m.cursor = 0
			}
		case "enter":
			m.chosen = true
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m selectModel) View() string {
	if m.chosen || m.quitting {
		return ""
	}

	var b strings.Builder
	b.WriteString(tuiTitle.Render(m.title) + "\n\n")

	for i, opt := range m.options {
		cursor := "  "
		style := tuiDim
		if i == m.cursor {
			cursor = tuiAccent.Render("→ ")
			style = tuiSelected
		}
		b.WriteString(fmt.Sprintf("%s%s\n", cursor, style.Render(opt.Label)))
	}

	b.WriteString(tuiDim.Render("\n↑/↓ select · enter confirm · esc cancel"))
	return b.String()
}

// tuiSelect mostra un menu interattivo Bubble Tea (con fallback numerico se non-TTY).
func tuiSelect(title string, options []tuiOption, defaultIdx int) (string, error) {
	if len(options) == 0 {
		return "", fmt.Errorf("nessuna opzione disponibile")
	}
	idx := defaultIdx
	if idx < 0 || idx >= len(options) {
		idx = 0
	}

	if !isStdinTTY() {
		fmt.Println(title)
		for i, opt := range options {
			defMark := " "
			if i == idx {
				defMark = "*"
			}
			fmt.Printf("  %s [%d] %s\n", defMark, i+1, opt.Label)
		}
		fmt.Printf("Scelta [1-%d] (Invio=%d): ", len(options), idx+1)
		line, err := getStdinReader().ReadString('\n')
		if err != nil && strings.TrimSpace(line) == "" {
			return "", err
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			return options[idx].Value, nil
		}
		n, convErr := strconv.Atoi(trimmed)
		if convErr != nil || n < 1 || n > len(options) {
			return "", fmt.Errorf("scelta non valida: %s", trimmed)
		}
		return options[n-1].Value, nil
	}

	m := selectModel{
		title:   title,
		options: options,
		cursor:  idx,
	}
	final, err := tea.NewProgram(m).Run()
	if err != nil {
		return "", err
	}
	fm := final.(selectModel)
	if fm.quitting {
		return "", fmt.Errorf("operazione annullata")
	}
	return fm.options[fm.cursor].Value, nil
}

// --- CONFIRM ---

type confirmModel struct {
	title    string
	value    bool
	chosen   bool
	quitting bool
}

func (m confirmModel) Init() tea.Cmd { return nil }

func (m confirmModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "esc":
			m.quitting = true
			return m, tea.Quit
		case "left", "h", "right", "l", "tab":
			m.value = !m.value
		case "y", "Y", "s", "S":
			m.value = true
			m.chosen = true
			return m, tea.Quit
		case "n", "N":
			m.value = false
			m.chosen = true
			return m, tea.Quit
		case "enter":
			m.chosen = true
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m confirmModel) View() string {
	if m.chosen || m.quitting {
		return ""
	}

	yes := tuiDim.Render("  Yes  ")
	no := tuiDim.Render("  No  ")
	if m.value {
		yes = tuiSelected.Render("[ Yes ]")
	} else {
		no = tuiSelected.Render("[ No ]")
	}

	return fmt.Sprintf("%s  %s  %s\n%s",
		tuiTitle.Render(m.title),
		yes, no,
		tuiDim.Render("←/→ switch · enter confirm · esc cancel"))
}

// tuiConfirm chiede conferma Sì/No tramite Bubble Tea (o fallback riga se non-TTY).
func tuiConfirm(prompt string, defaultYes bool) (bool, error) {
	if !isStdinTTY() {
		hint := "[y/N]"
		if defaultYes {
			hint = "[Y/n]"
		}
		fmt.Printf("%s %s: ", prompt, hint)
		line, err := getStdinReader().ReadString('\n')
		if err != nil && strings.TrimSpace(line) == "" {
			return false, err
		}
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans == "" {
			return defaultYes, nil
		}
		return ans == "y" || ans == "yes" || ans == "s" || ans == "si" || ans == "sì", nil
	}

	m := confirmModel{
		title: prompt,
		value: defaultYes,
	}
	final, err := tea.NewProgram(m).Run()
	if err != nil {
		return defaultYes, err
	}
	fm := final.(confirmModel)
	if fm.quitting {
		return false, fmt.Errorf("operazione annullata")
	}
	return fm.value, nil
}

// --- PASSWORD (CON DOPPIA VERIFICA) ---

type passwordPairModel struct {
	title    string
	inputs   [2]textinput.Model
	focused  int
	err      string
	done     bool
	quitting bool
}

func newPasswordPairModel(title string) passwordPairModel {
	pass := textinput.New()
	pass.Placeholder = "passphrase"
	pass.EchoMode = textinput.EchoPassword
	pass.EchoCharacter = '*'
	pass.Prompt = ""
	pass.Focus()

	confirm := textinput.New()
	confirm.Placeholder = "confirm passphrase"
	confirm.EchoMode = textinput.EchoPassword
	confirm.EchoCharacter = '*'
	confirm.Prompt = ""

	return passwordPairModel{
		title:  title,
		inputs: [2]textinput.Model{pass, confirm},
	}
}

func (m passwordPairModel) Init() tea.Cmd {
	return textinput.Blink
}

func (m passwordPairModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "esc":
			m.quitting = true
			return m, tea.Quit
		case "tab", "shift+tab", "up", "down":
			m.err = ""
			m.focused = (m.focused + 1) % 2
			for i := range m.inputs {
				if i == m.focused {
					m.inputs[i].Focus()
				} else {
					m.inputs[i].Blur()
				}
			}
			return m, nil
		case "enter":
			if m.focused == 0 {
				m.focused = 1
				m.inputs[0].Blur()
				m.inputs[1].Focus()
				return m, nil
			}
			p1 := m.inputs[0].Value()
			p2 := m.inputs[1].Value()
			if strings.TrimSpace(p1) == "" {
				m.err = "Passphrase cannot be empty."
				m.focused = 0
				m.inputs[1].Blur()
				m.inputs[0].Focus()
				return m, nil
			}
			if p1 != p2 {
				m.err = "Passphrases do not match."
				m.inputs[1].SetValue("")
				return m, nil
			}
			m.done = true
			return m, tea.Quit
		}
	}

	var cmd tea.Cmd
	m.inputs[m.focused], cmd = m.inputs[m.focused].Update(msg)
	return m, cmd
}

func (m passwordPairModel) View() string {
	if m.done || m.quitting {
		return ""
	}

	mark0, mark1 := "  ", "  "
	if m.focused == 0 {
		mark0 = tuiAccent.Render("→ ")
	} else {
		mark1 = tuiAccent.Render("→ ")
	}

	var b strings.Builder
	b.WriteString(tuiTitle.Render(m.title) + "\n\n")
	b.WriteString(fmt.Sprintf("%sPassphrase: %s\n", mark0, m.inputs[0].View()))
	b.WriteString(fmt.Sprintf("%sConfirm:    %s\n", mark1, m.inputs[1].View()))

	if m.err != "" {
		b.WriteString("\n" + tuiError.Render("  "+m.err))
	}
	b.WriteString("\n" + tuiDim.Render("  tab/↑/↓ switch field · enter confirm · esc cancel"))
	return b.String()
}

// tuiPasswordConfirm legge e verifica una passphrase con doppia digitazione in un unico form Bubble Tea.
func tuiPasswordConfirm(title string) (string, error) {
	if !isStdinTTY() {
		r := getStdinReader()
		for {
			fmt.Printf("%s: ", title)
			l1, err := r.ReadString('\n')
			if err != nil && strings.TrimSpace(l1) == "" {
				return "", err
			}
			p1 := strings.TrimRight(l1, "\r\n")
			if strings.TrimSpace(p1) == "" {
				fmt.Println("La passphrase non può essere vuota.")
				continue
			}
			fmt.Print("Confirm passphrase: ")
			l2, err := r.ReadString('\n')
			if err != nil && strings.TrimSpace(l2) == "" {
				return "", err
			}
			p2 := strings.TrimRight(l2, "\r\n")
			if p1 != p2 {
				fmt.Println("Le passphrase non coincidono. Riprova.")
				continue
			}
			return p1, nil
		}
	}

	m := newPasswordPairModel(title)
	final, err := tea.NewProgram(m).Run()
	if err != nil {
		return "", err
	}
	fm := final.(passwordPairModel)
	if fm.quitting {
		return "", fmt.Errorf("operazione annullata")
	}
	return fm.inputs[0].Value(), nil
}
