package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	CustomYAMLPath    = "/etc/penguins-eggs.d/custom.yaml"
	CustomExcludePath = "/etc/penguins-eggs.d/custom.exclude.list"
)

// Settings rappresenta la configurazione persistente di penguins-eggs (/etc/penguins-eggs.d/custom.yaml).
type Settings struct {
	WorkDir          string
	TargetDir        string
	User             string
	Password         string
	CompressionAlgo  string
	CompressionLevel int
	ISOPrefix        string
	Installer        string
	RamMode          bool
	Anonymous        bool
}

// DefaultSettings restituisce i valori predefiniti quando custom.yaml non esiste o omette campi.
func DefaultSettings(calamaresInstalled bool) Settings {
	installer := "krill"
	if calamaresInstalled {
		installer = "calamares"
	}
	return Settings{
		WorkDir:          "/home/eggs",
		User:             "live",
		Password:         "evolution",
		CompressionAlgo:  "zstd",
		CompressionLevel: 3,
		ISOPrefix:        "",
		Installer:        installer,
		RamMode:          true,
	}
}

// Load carica /etc/penguins-eggs.d/custom.yaml applicando i valori di default.
func Load(calamaresInstalled bool) Settings {
	s, _ := LoadFrom(CustomYAMLPath, calamaresInstalled)
	return s
}

// LoadFrom legge un file custom.yaml senza dipendenze YAML esterne.
func LoadFrom(path string, calamaresInstalled bool) (Settings, error) {
	s := DefaultSettings(calamaresInstalled)
	raw, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	parseCustomYAML(string(raw), &s)
	return s, nil
}

func parseCustomYAML(content string, s *Settings) {
	section := ""
	subSection := ""

	for _, rawLine := range strings.Split(content, "\n") {
		// Rimuove commenti finali fuori dalle virgolette
		line := stripYAMLComment(rawLine)
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		indent := countLeadingSpaces(line)
		key, val, hasColon := strings.Cut(trimmed, ":")
		if !hasColon {
			continue
		}
		key = strings.TrimSpace(key)
		val = unquoteYAML(strings.TrimSpace(val))

		switch {
		case indent == 0:
			if key == "anonymous" && val != "" {
				if b, err := strconv.ParseBool(val); err == nil {
					s.Anonymous = b
				}
				continue
			}
			section = key
			subSection = ""

		case indent >= 2 && indent < 4 && section == "remaster":
			if val == "" && key == "compression" {
				subSection = "compression"
				continue
			}
			subSection = ""
			switch key {
			case "work_dir", "workdir":
				if val != "" {
					s.WorkDir = val
				}
			case "target_dir", "targetdir":
				s.TargetDir = val
			case "user":
				if val != "" {
					s.User = val
				}
			case "password":
				if val != "" {
					s.Password = val
				}
			case "iso_prefix":
				s.ISOPrefix = val
			case "installer":
				if val != "" {
					s.Installer = val
				}
			case "ram_mode":
				if b, err := strconv.ParseBool(val); err == nil {
					s.RamMode = b
				}
			case "anonymous":
				if b, err := strconv.ParseBool(val); err == nil {
					s.Anonymous = b
				}
			}

		case indent >= 4 && section == "remaster" && subSection == "compression":
			switch key {
			case "algorithm":
				if val != "" {
					s.CompressionAlgo = val
				}
			case "level":
				if n, err := strconv.Atoi(val); err == nil && n > 0 {
					s.CompressionLevel = n
				}
			}
		}
	}
}

// Save salva Settings in /etc/penguins-eggs.d/custom.yaml.
func Save(s Settings) error {
	return SaveTo(CustomYAMLPath, s)
}

// SaveTo serializza Settings nel formato YAML canonico compatibile con custom.yaml.
func SaveTo(path string, s Settings) error {
	var b strings.Builder
	b.WriteString("# custom.yaml - penguins-eggs configuration overrides\n")
	b.WriteString("remaster:\n")
	if s.WorkDir != "" && s.WorkDir != "/home/eggs" {
		b.WriteString(fmt.Sprintf("  work_dir: %q\n", s.WorkDir))
	}
	if s.TargetDir != "" {
		b.WriteString(fmt.Sprintf("  target_dir: %q\n", s.TargetDir))
	}
	if s.User != "" && s.User != "live" {
		b.WriteString(fmt.Sprintf("  user: %q\n", s.User))
	}
	if s.Password == "" {
		s.Password = "evolution"
	}
	b.WriteString(fmt.Sprintf("  password: %q\n", s.Password))
	b.WriteString("  compression:\n")
	algo := s.CompressionAlgo
	if algo == "" {
		algo = "zstd"
	}
	b.WriteString(fmt.Sprintf("    algorithm: %q\n", algo))
	if s.CompressionLevel > 0 {
		b.WriteString(fmt.Sprintf("    level: %d\n", s.CompressionLevel))
	}
	if s.ISOPrefix != "" {
		b.WriteString(fmt.Sprintf("  iso_prefix: %q\n", s.ISOPrefix))
	}
	if s.Installer != "" {
		b.WriteString(fmt.Sprintf("  installer: %q\n", s.Installer))
	}
	if !s.RamMode {
		b.WriteString("  ram_mode: false\n")
	}
	if s.Anonymous {
		b.WriteString("  anonymous: true\n")
	}

	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(b.String()), 0644)
}

// DefaultExcludeTemplate restituisce il modello iniziale per /etc/penguins-eggs.d/custom.exclude.list.
func DefaultExcludeTemplate() string {
	return strings.Join([]string{
		"# custom.exclude.list - pattern aggiuntivi esclusi da mksquashfs (relativi a /)",
		"# Un percorso o wildcard per riga, es.:",
		"# opt/grande-sdk/*",
		"# var/log/*.old",
		"",
	}, "\n")
}

func stripYAMLComment(line string) string {
	inSingle := false
	inDouble := false
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle && (i == 0 || line[i-1] != '\\') {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble {
				return line[:i]
			}
		}
	}
	return line
}

func countLeadingSpaces(s string) int {
	n := 0
	for _, r := range s {
		if r == ' ' {
			n++
		} else if r == '\t' {
			n += 2
		} else {
			break
		}
	}
	return n
}

func unquoteYAML(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			if unq, err := strconv.Unquote(s); err == nil && s[0] == '"' {
				return unq
			}
			return s[1 : len(s)-1]
		}
	}
	return s
}
