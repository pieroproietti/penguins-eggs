package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"penguins-eggs/src/config"
	"penguins-eggs/src/sysinstall"
)

func runConfig(args []string) int {
	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	showOnly := fs.Bool("show", false, "Print current configuration without launching the interactive TUI")
	fs.Usage = func() {
		fmt.Println("Usage:")
		fmt.Println("  sudo eggs config [--show]")
		fmt.Println("\nView and edit penguins-eggs configuration (/etc/penguins-eggs.d/custom.yaml and custom.exclude.list).")
		fmt.Println("\nOptions:")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	cfg := config.Load(sysinstall.HasCalamaresBinary())
	if *showOnly {
		printConfigSummary(cfg)
		return 0
	}

	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "Errore config: la modifica di /etc/penguins-eggs.d richiede root (usa 'sudo eggs config' oppure 'eggs config --show').")
		return 1
	}

	fd := int(os.Stdin.Fd())
	orig, ok := enableCmdRawMode(fd)
	if !ok {
		printConfigSummary(cfg)
		fmt.Fprintln(os.Stderr, "Terminale non interattivo: modifica direttamente "+config.CustomYAMLPath)
		return 1
	}
	defer restoreCmdRawMode(fd, orig)

	saved, err := runInteractiveConfigTUI(fd, orig, cfg)
	fmt.Print("\x1b[2J\x1b[H")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Errore config: %v\n", err)
		return 1
	}
	if saved {
		fmt.Printf("==> Configurazione salvata in %s\n", config.CustomYAMLPath)
	} else {
		fmt.Println("==> Uscita senza modifiche.")
	}
	return 0
}

func printConfigSummary(s config.Settings) {
	prefix := s.ISOPrefix
	if prefix == "" {
		prefix = "(default: egg-of)"
	}
	fmt.Printf("=== Configurazione penguins-eggs (%s) ===\n", config.CustomYAMLPath)
	fmt.Printf("WorkDir:          %s\n", s.WorkDir)
	if s.TargetDir != "" {
		fmt.Printf("TargetDir:        %s\n", s.TargetDir)
	}
	fmt.Printf("Live User:        %s\n", s.User)
	fmt.Printf("Live Password:    %s\n", s.Password)
	fmt.Printf("Compression:      %s (level %d)\n", s.CompressionAlgo, s.CompressionLevel)
	fmt.Printf("ISO Prefix:       %s\n", prefix)
	fmt.Printf("RAM Mode:         %v\n", s.RamMode)
	fmt.Printf("Installer:        %s\n", s.Installer)
}

func runInteractiveConfigTUI(fd int, origTermios interface{}, state config.Settings) (bool, error) {
	_ = origTermios
	algos := []string{"zstd", "xz", "gzip"}
	installers := []string{"krill", "calamares"}

	algoIdx := 0
	for i, a := range algos {
		if a == state.CompressionAlgo {
			algoIdx = i
			break
		}
	}
	instIdx := 0
	for i, inst := range installers {
		if inst == state.Installer {
			instIdx = i
			break
		}
	}

	levelStr := strconv.Itoa(state.CompressionLevel)
	if state.CompressionLevel <= 0 {
		levelStr = "3"
	}

	tab := 0 // 0=Settings, 1=Excludes, 2=Save
	focus := 0
	saveFocus := 0
	statusErr := ""

	const settingsCount = 7

	render := func() {
		var b strings.Builder
		b.WriteString("\x1b[2J\x1b[H")
		b.WriteString("\x1b[1;33mpenguins-eggs configuration\x1b[0m\r\n\r\n")

		tabNames := []string{"Settings", "Excludes", "Save"}
		for i, t := range tabNames {
			if i == tab {
				b.WriteString(fmt.Sprintf(" \x1b[1;30;46m %s \x1b[0m ", t))
			} else {
				b.WriteString(fmt.Sprintf(" \x1b[90m[%s]\x1b[0m ", t))
			}
		}
		b.WriteString("\r\n\r\n")

		switch tab {
		case 0:
			rows := []struct {
				label string
				val   string
			}{
				{"Live User", state.User},
				{"Live Password", state.Password},
				{"Algorithm", fmt.Sprintf("‹ %s ›", algos[algoIdx])},
				{"Level (zstd)", levelStr},
				{"ISO Prefix", displayOrAuto(state.ISOPrefix)},
				{"RAM Mode", fmt.Sprintf("‹ %s ›", enabledLabel(state.RamMode))},
				{"Installer", fmt.Sprintf("‹ %s ›", installers[instIdx])},
			}
			for i, r := range rows {
				mark := "  "
				if i == focus {
					mark = "\x1b[1;36m→ \x1b[0m"
				}
				b.WriteString(fmt.Sprintf("%s%-15s : %s\r\n", mark, r.label, r.val))
			}
			b.WriteString("\r\n\x1b[90mTab: cambia scheda · ↑/↓: sposta · ←/→: cambia opzione · digita per modificare · Esc: esci\x1b[0m\r\n")

		case 1:
			b.WriteString(fmt.Sprintf("  File esclusioni: \x1b[36m%s\x1b[0m\r\n\r\n", config.CustomExcludePath))
			if raw, err := os.ReadFile(config.CustomExcludePath); err != nil {
				b.WriteString("  \x1b[90m(file non ancora presente — verrà creato alla prima modifica)\x1b[0m\r\n")
			} else {
				shown := 0
				for _, ln := range strings.Split(string(raw), "\n") {
					ln = strings.TrimSpace(ln)
					if ln == "" || strings.HasPrefix(ln, "#") {
						continue
					}
					b.WriteString(fmt.Sprintf("    %s\r\n", ln))
					shown++
					if shown >= 8 {
						b.WriteString("    ...\r\n")
						break
					}
				}
				if shown == 0 {
					b.WriteString("  \x1b[90m(nessun pattern attivo impostato)\x1b[0m\r\n")
				}
			}
			b.WriteString("\r\n  Premi \x1b[1;36mInvio\x1b[0m per aprire nell'editor ($EDITOR / nano / vi)\r\n")
			b.WriteString("\r\n\x1b[90mTab: cambia scheda · Invio: apri editor · Esc: esci\x1b[0m\r\n")

		case 2:
			opts := []string{"Save and exit", "Exit without saving"}
			for i, o := range opts {
				if i == saveFocus {
					b.WriteString(fmt.Sprintf("  \x1b[1;36m→ %s\x1b[0m\r\n", o))
				} else {
					b.WriteString(fmt.Sprintf("    %s\r\n", o))
				}
			}
			if statusErr != "" {
				b.WriteString(fmt.Sprintf("\r\n  \x1b[31m%s\x1b[0m\r\n", statusErr))
			}
			b.WriteString("\r\n\x1b[90mTab: cambia scheda · ↑/↓: seleziona · Invio: conferma\x1b[0m\r\n")
		}

		fmt.Print(b.String())
	}

	editText := func(fn func(string) string) {
		switch focus {
		case 0:
			state.User = fn(state.User)
		case 1:
			state.Password = fn(state.Password)
		case 3:
			levelStr = fn(levelStr)
		case 4:
			state.ISOPrefix = fn(state.ISOPrefix)
		}
	}

	for {
		render()
		ev, err := readCmdKey(os.Stdin)
		if err != nil {
			return false, err
		}

		switch ev.kind {
		case cmdKeyCtrlC, cmdKeyEsc:
			return false, nil
		case cmdKeyTab:
			tab = (tab + 1) % 3
			continue
		case cmdKeyShiftTab:
			tab = (tab + 2) % 3
			continue
		}

		switch tab {
		case 0:
			switch ev.kind {
			case cmdKeyUp:
				focus = (focus - 1 + settingsCount) % settingsCount
			case cmdKeyDown, cmdKeyEnter:
				focus = (focus + 1) % settingsCount
			case cmdKeyLeft:
				switch focus {
				case 2:
					algoIdx = (algoIdx - 1 + len(algos)) % len(algos)
				case 5:
					state.RamMode = !state.RamMode
				case 6:
					instIdx = (instIdx - 1 + len(installers)) % len(installers)
				}
			case cmdKeyRight:
				switch focus {
				case 2:
					algoIdx = (algoIdx + 1) % len(algos)
				case 5:
					state.RamMode = !state.RamMode
				case 6:
					instIdx = (instIdx + 1) % len(installers)
				}
			case cmdKeyBackspace:
				editText(dropLastRune)
			case cmdKeyRune:
				if focus == 3 && (ev.ch < '0' || ev.ch > '9') {
					continue
				}
				editText(func(cur string) string { return cur + string(ev.ch) })
			}

		case 1:
			if ev.kind == cmdKeyEnter {
				openExcludeEditor(fd)
			}

		case 2:
			switch ev.kind {
			case cmdKeyUp, cmdKeyDown:
				saveFocus = 1 - saveFocus
			case cmdKeyEnter:
				if saveFocus == 1 {
					return false, nil
				}
				state.CompressionAlgo = algos[algoIdx]
				if lvl, convErr := strconv.Atoi(strings.TrimSpace(levelStr)); convErr == nil && lvl > 0 {
					state.CompressionLevel = lvl
				} else {
					state.CompressionLevel = 3
				}
				state.Installer = installers[instIdx]
				if strings.TrimSpace(state.User) == "" {
					state.User = "live"
				}
				if state.Password == "" {
					state.Password = "evolution"
				}
				if sErr := config.Save(state); sErr != nil {
					statusErr = sErr.Error()
					continue
				}
				return true, nil
			}
		}
	}
}

func openExcludeEditor(fd int) {
	if _, err := os.Stat(config.CustomExcludePath); os.IsNotExist(err) {
		_ = os.MkdirAll("/etc/penguins-eggs.d", 0755)
		_ = os.WriteFile(config.CustomExcludePath, []byte(config.DefaultExcludeTemplate()), 0644)
	}

	editor := strings.TrimSpace(os.Getenv("EDITOR"))
	if editor == "" {
		for _, cand := range []string{"nano", "vim", "vi"} {
			if p, err := exec.LookPath(cand); err == nil {
				editor = p
				break
			}
		}
	}
	if editor == "" {
		return
	}

	// Salviamo ed eseguiamo l'editor riabilitando echo/icanon/isig/opost
	orig, ok := getTermios(fd)
	if ok {
		cooked := orig
		cooked.Iflag |= syscall.ICRNL | syscall.IXON
		cooked.Oflag |= syscall.OPOST
		cooked.Lflag |= syscall.ECHO | syscall.ICANON | syscall.IEXTEN | syscall.ISIG
		restoreCmdRawMode(fd, cooked)
		defer restoreCmdRawMode(fd, orig)
	}

	cmd := exec.Command(editor, config.CustomExcludePath)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	_ = cmd.Run()
}

func displayOrAuto(v string) string {
	if strings.TrimSpace(v) == "" {
		return "\x1b[90m(auto: egg-of)\x1b[0m"
	}
	return v
}

func enabledLabel(b bool) string {
	if b {
		return "enabled"
	}
	return "disabled"
}

func dropLastRune(s string) string {
	if s == "" {
		return ""
	}
	_, size := utf8.DecodeLastRuneInString(s)
	return s[:len(s)-size]
}
