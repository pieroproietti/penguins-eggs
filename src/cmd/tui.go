package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"
)

type cmdKeyKind int

const (
	cmdKeyUnknown cmdKeyKind = iota
	cmdKeyUp
	cmdKeyDown
	cmdKeyLeft
	cmdKeyRight
	cmdKeyEnter
	cmdKeyTab
	cmdKeyShiftTab
	cmdKeyEsc
	cmdKeyCtrlC
	cmdKeyBackspace
	cmdKeyRune
)

type cmdKeyEvent struct {
	kind cmdKeyKind
	ch   rune
}

type tuiOption struct {
	Label string
	Value string
}

func getTermios(fd int) (syscall.Termios, bool) {
	var orig syscall.Termios
	_, _, errno := syscall.Syscall6(
		syscall.SYS_IOCTL,
		uintptr(fd),
		uintptr(syscall.TCGETS),
		uintptr(unsafe.Pointer(&orig)),
		0, 0, 0,
	)
	return orig, errno == 0
}

func enableCmdRawMode(fd int) (syscall.Termios, bool) {
	orig, ok := getTermios(fd)
	if !ok {
		return orig, false
	}

	raw := orig
	raw.Iflag &^= syscall.BRKINT | syscall.ICRNL | syscall.INPCK | syscall.ISTRIP | syscall.IXON
	raw.Oflag &^= syscall.OPOST
	raw.Cflag |= syscall.CS8
	raw.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.IEXTEN | syscall.ISIG
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0

	_, _, errno := syscall.Syscall6(
		syscall.SYS_IOCTL,
		uintptr(fd),
		uintptr(syscall.TCSETS),
		uintptr(unsafe.Pointer(&raw)),
		0, 0, 0,
	)
	return orig, errno == 0
}

func restoreCmdRawMode(fd int, orig syscall.Termios) {
	_, _, _ = syscall.Syscall6(
		syscall.SYS_IOCTL,
		uintptr(fd),
		uintptr(syscall.TCSETS),
		uintptr(unsafe.Pointer(&orig)),
		0, 0, 0,
	)
}

func readCmdKey(f *os.File) (cmdKeyEvent, error) {
	var buf [8]byte
	n, err := f.Read(buf[:])
	if err != nil {
		return cmdKeyEvent{}, err
	}
	if n == 0 {
		return cmdKeyEvent{kind: cmdKeyUnknown}, nil
	}

	switch buf[0] {
	case 3:
		return cmdKeyEvent{kind: cmdKeyCtrlC}, nil
	case '\r', '\n':
		return cmdKeyEvent{kind: cmdKeyEnter}, nil
	case '\t':
		return cmdKeyEvent{kind: cmdKeyTab}, nil
	case 127, 8:
		return cmdKeyEvent{kind: cmdKeyBackspace}, nil
	case 0x1b:
		if n >= 3 && (buf[1] == '[' || buf[1] == 'O') {
			switch buf[2] {
			case 'A':
				return cmdKeyEvent{kind: cmdKeyUp}, nil
			case 'B':
				return cmdKeyEvent{kind: cmdKeyDown}, nil
			case 'C':
				return cmdKeyEvent{kind: cmdKeyRight}, nil
			case 'D':
				return cmdKeyEvent{kind: cmdKeyLeft}, nil
			case 'Z':
				return cmdKeyEvent{kind: cmdKeyShiftTab}, nil
			}
		}
		return cmdKeyEvent{kind: cmdKeyEsc}, nil
	}

	r, _ := utf8.DecodeRune(buf[:n])
	if r != utf8.RuneError {
		return cmdKeyEvent{kind: cmdKeyRune, ch: r}, nil
	}
	return cmdKeyEvent{kind: cmdKeyUnknown}, nil
}

// tuiSelect mostra un menu interattivo navigabile con frecce ↑/↓ (o fallback numerico se non-TTY).
func tuiSelect(title string, options []tuiOption, defaultIdx int) (string, error) {
	if len(options) == 0 {
		return "", fmt.Errorf("nessuna opzione disponibile")
	}
	idx := defaultIdx
	if idx < 0 || idx >= len(options) {
		idx = 0
	}

	fd := int(os.Stdin.Fd())
	orig, ok := enableCmdRawMode(fd)
	if !ok {
		fmt.Println(title)
		for i, opt := range options {
			defMark := " "
			if i == idx {
				defMark = "*"
			}
			fmt.Printf("  %s [%d] %s\n", defMark, i+1, opt.Label)
		}
		fmt.Printf("Scelta [1-%d] (Invio=%d): ", len(options), idx+1)
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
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
	defer restoreCmdRawMode(fd, orig)

	render := func(first bool) {
		if !first {
			fmt.Printf("\x1b[%dA", len(options)+2)
		}
		fmt.Printf("\r\x1b[2K\x1b[1;33m%s\x1b[0m\r\n", title)
		for i, opt := range options {
			if i == idx {
				fmt.Printf("\r\x1b[2K  \x1b[1;36m→ %s\x1b[0m\r\n", opt.Label)
			} else {
				fmt.Printf("\r\x1b[2K    %s\r\n", opt.Label)
			}
		}
		fmt.Printf("\r\x1b[2K  \x1b[90m(↑/↓ seleziona · Invio conferma · Esc annulla)\x1b[0m\r\n")
	}

	render(true)
	for {
		ev, err := readCmdKey(os.Stdin)
		if err != nil {
			return "", err
		}
		switch ev.kind {
		case cmdKeyUp:
			idx = (idx - 1 + len(options)) % len(options)
			render(false)
		case cmdKeyDown:
			idx = (idx + 1) % len(options)
			render(false)
		case cmdKeyEnter:
			fmt.Print("\r\n")
			return options[idx].Value, nil
		case cmdKeyEsc, cmdKeyCtrlC:
			fmt.Print("\r\n")
			return "", fmt.Errorf("operazione annullata")
		}
	}
}

// tuiConfirm chiede conferma Sì/No con frecce ←/→ o tasti y/s/n.
func tuiConfirm(prompt string, defaultYes bool) (bool, error) {
	yes := defaultYes
	fd := int(os.Stdin.Fd())
	orig, ok := enableCmdRawMode(fd)
	if !ok {
		hint := "[y/N]"
		if defaultYes {
			hint = "[Y/n]"
		}
		fmt.Printf("%s %s: ", prompt, hint)
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && strings.TrimSpace(line) == "" {
			return false, err
		}
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans == "" {
			return defaultYes, nil
		}
		return ans == "y" || ans == "yes" || ans == "s" || ans == "si" || ans == "sì", nil
	}
	defer restoreCmdRawMode(fd, orig)

	render := func() {
		yesLbl := "  Yes  "
		noLbl := "  No  "
		if yes {
			yesLbl = "\x1b[1;30;46m  Yes  \x1b[0m"
		} else {
			noLbl = "\x1b[1;30;46m  No  \x1b[0m"
		}
		fmt.Printf("\r\x1b[2K\x1b[1m%s\x1b[0m  %s  %s", prompt, yesLbl, noLbl)
	}

	render()
	for {
		ev, err := readCmdKey(os.Stdin)
		if err != nil {
			return false, err
		}
		switch ev.kind {
		case cmdKeyLeft, cmdKeyRight, cmdKeyTab:
			yes = !yes
			render()
		case cmdKeyRune:
			switch ev.ch {
			case 'y', 'Y', 's', 'S':
				fmt.Print("\r\n")
				return true, nil
			case 'n', 'N':
				fmt.Print("\r\n")
				return false, nil
			}
		case cmdKeyEnter:
			fmt.Print("\r\n")
			return yes, nil
		case cmdKeyEsc, cmdKeyCtrlC:
			fmt.Print("\r\n")
			return false, fmt.Errorf("operazione annullata")
		}
	}
}

// tuiPassword legge una passphrase da terminale mascherando i caratteri con '*'.
func tuiPassword(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	orig, ok := enableCmdRawMode(fd)
	if !ok {
		fmt.Printf("%s: ", prompt)
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && strings.TrimSpace(line) == "" {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	defer restoreCmdRawMode(fd, orig)

	var runes []rune
	render := func() {
		masked := strings.Repeat("*", len(runes))
		fmt.Printf("\r\x1b[2K\x1b[1m%s:\x1b[0m %s", prompt, masked)
	}

	render()
	for {
		ev, err := readCmdKey(os.Stdin)
		if err != nil {
			fmt.Print("\r\n")
			return "", err
		}
		switch ev.kind {
		case cmdKeyEnter:
			fmt.Print("\r\n")
			return string(runes), nil
		case cmdKeyBackspace:
			if len(runes) > 0 {
				runes = runes[:len(runes)-1]
				render()
			}
		case cmdKeyRune:
			if ev.ch >= 32 {
				runes = append(runes, ev.ch)
				render()
			}
		case cmdKeyEsc, cmdKeyCtrlC:
			fmt.Print("\r\n")
			return "", fmt.Errorf("operazione annullata")
		}
	}
}
