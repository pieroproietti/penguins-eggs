package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// ClientConfigTarget descrive un file JSON di configurazione client MCP supportato.
type ClientConfigTarget struct {
	Name         string
	RelativePath string
	ServersKey   string // Default: "mcpServers" (es. "context_servers" per Zed)
	UseZedSchema bool   // Zed richiede {"command": {"path": ..., "args": [...]}}
}

func (t ClientConfigTarget) serversKey() string {
	if t.ServersKey != "" {
		return t.ServersKey
	}
	return "mcpServers"
}

func (t ClientConfigTarget) buildNode(eggsBin string) map[string]interface{} {
	if t.UseZedSchema {
		return map[string]interface{}{
			"command": map[string]interface{}{
				"path": eggsBin,
				"args": []string{"mcp", "start"},
			},
		}
	}
	return map[string]interface{}{
		"command": eggsBin,
		"args":    []string{"mcp", "start"},
	}
}

var defaultClientTargets = []ClientConfigTarget{
	{Name: "Antigravity (IDE & CLI)", RelativePath: ".gemini/config/mcp_config.json"},
	{Name: "Antigravity (Legacy)", RelativePath: ".config/antigravity/mcp.json"},
	{Name: "Claude Desktop", RelativePath: ".config/Claude/claude_desktop_config.json"},
	{Name: "Roo-Cline (VSCode Server)", RelativePath: ".vscode-server/data/User/globalStorage/rooveterinaryinc.roo-cline/settings/cline_mcp_settings.json"},
	{Name: "Roo-Cline (VSCode Local)", RelativePath: ".config/Code/User/globalStorage/rooveterinaryinc.roo-cline/settings/cline_mcp_settings.json"},
	{Name: "Cursor Editor", RelativePath: ".cursor/mcp.json"},
	{Name: "Zed Editor", RelativePath: ".config/zed/settings.json", ServersKey: "context_servers", UseZedSchema: true},
}

const mcpSudoersPath = "/etc/sudoers.d/penguins-eggs-mcp"

// buildSudoersContent genera il contenuto di /etc/sudoers.d/penguins-eggs-mcp
// deduplicando i percorsi standard ed escludendo binari temporanei (es. /tmp/go-build*) o non sicuri.
func buildSudoersContent(extraBins ...string) string {
	candidates := []string{
		"/usr/bin/eggs",
		"/usr/local/bin/eggs",
		"/usr/bin/chef",
		"/usr/local/bin/chef",
	}
	candidates = append(candidates, extraBins...)

	seen := make(map[string]bool, len(candidates))
	var allowed []string
	for _, raw := range candidates {
		p := strings.TrimSpace(raw)
		if !isSafeSudoersBinaryPath(p) {
			continue
		}
		clean := filepath.Clean(p)
		if !seen[clean] {
			seen[clean] = true
			allowed = append(allowed, clean)
		}
	}

	return fmt.Sprintf(
		"# penguins-eggs MCP passwordless sudo access\nALL ALL=(ALL) NOPASSWD: %s\n",
		strings.Join(allowed, ", "),
	)
}

func isSafeSudoersBinaryPath(p string) bool {
	if p == "" || !filepath.IsAbs(p) {
		return false
	}
	if strings.ContainsAny(p, " \t\r\n,:*?[]!") {
		return false
	}
	if isEphemeralBinaryPath(p) {
		return false
	}
	return true
}

// ensureAntigravityConfigDir assicura che ~/.gemini/config esista (con ownership corretta),
// così Antigravity IDE e Antigravity CLI rilevano subito mcp_config.json.
func ensureAntigravityConfigDir(homeDir string, isPrimaryUser bool, uid, gid int) {
	geminiDir := filepath.Join(homeDir, ".gemini")
	geminiExisted := true
	if _, err := os.Stat(geminiDir); os.IsNotExist(err) {
		if !isPrimaryUser {
			// Per /root secondario, crea config solo se /root/.gemini esiste già.
			return
		}
		geminiExisted = false
	}

	cfgDir := filepath.Join(geminiDir, "config")
	cfgExisted := true
	if _, err := os.Stat(cfgDir); os.IsNotExist(err) {
		cfgExisted = false
		if err := os.MkdirAll(cfgDir, 0755); err != nil {
			return
		}
	}

	if isPrimaryUser && uid != 0 {
		if !geminiExisted {
			_ = os.Chown(geminiDir, uid, gid)
		}
		if !cfgExisted {
			_ = os.Chown(cfgDir, uid, gid)
		}
	}
}

// Enable configura la regola sudoers NOPASSWD e registra il server MCP nei client AI rilevati.
func Enable(out io.Writer) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("mcp enable richiede privilegi di root (esegui: sudo eggs mcp enable)")
	}

	eggsBin := ResolveEggsBinaryPath()
	chefBin := ResolveChefBinaryPath()
	sudoersContent := buildSudoersContent(eggsBin, chefBin)
	if err := os.WriteFile(mcpSudoersPath, []byte(sudoersContent), 0440); err != nil {
		return fmt.Errorf("scrittura %s fallita: %w", mcpSudoersPath, err)
	}
	fmt.Fprintf(out, "==> Regola sudoers creata: %s\n", mcpSudoersPath)

	targetUser, targetHome, uid, gid := detectTargetUserHome()

	homes := []string{targetHome}
	if targetHome != "/root" {
		homes = append(homes, "/root")
	}

	configured := 0
	for _, homeDir := range homes {
		isPrimary := homeDir == targetHome
		ensureAntigravityConfigDir(homeDir, isPrimary, uid, gid)

		for _, target := range defaultClientTargets {
			filePath := filepath.Join(homeDir, target.RelativePath)
			if st, err := os.Stat(filepath.Dir(filePath)); err == nil && st.IsDir() {
				ok, uErr := upsertClientMCPNodeWithKey(filePath, target.serversKey(), target.buildNode(eggsBin))
				if uErr != nil {
					fmt.Fprintf(out, "==> Saltato %s (%s): %v (file esistente preservato)\n", target.Name, filePath, uErr)
					continue
				}
				if ok {
					if isPrimary && uid != 0 {
						_ = os.Chown(filePath, uid, gid)
					}
					fmt.Fprintf(out, "==> Configurato MCP in %s (%s)\n", target.Name, filePath)
					configured++
				}
			}
		}
	}

	fmt.Fprintf(out, "==> MCP penguins-eggs abilitato per %s (%d client aggiornati).\n", targetUser, configured)
	return nil
}

// Disable rimuove la regola sudoers e il nodo penguins-eggs dai file JSON dei client.
func Disable(out io.Writer) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("mcp disable richiede privilegi di root (esegui: sudo eggs mcp disable)")
	}

	if err := os.Remove(mcpSudoersPath); err == nil {
		fmt.Fprintf(out, "==> Rimossa regola sudoers: %s\n", mcpSudoersPath)
	}

	_, targetHome, uid, gid := detectTargetUserHome()
	homes := []string{targetHome}
	if targetHome != "/root" {
		homes = append(homes, "/root")
	}

	for _, homeDir := range homes {
		for _, target := range defaultClientTargets {
			filePath := filepath.Join(homeDir, target.RelativePath)
			if removeClientMCPNodeWithKey(filePath, target.serversKey()) {
				if homeDir == targetHome && uid != 0 {
					_ = os.Chown(filePath, uid, gid)
				}
				fmt.Fprintf(out, "==> Rimosso MCP da %s (%s)\n", target.Name, filePath)
			}
		}
	}

	fmt.Fprintln(out, "==> MCP penguins-eggs disabilitato.")
	return nil
}

// Status stampa lo stato di sudoers, configurazioni client e processi daemon `eggs mcp start`.
func Status(out io.Writer) error {
	fmt.Fprintln(out, "=== Stato MCP penguins-eggs ===")
	if _, err := os.Stat(mcpSudoersPath); err == nil {
		fmt.Fprintf(out, "Sudoers:          ENABLED (%s)\n", mcpSudoersPath)
	} else {
		fmt.Fprintln(out, "Sudoers:          NOT CONFIGURED")
	}

	_, targetHome, _, _ := detectTargetUserHome()
	for _, target := range defaultClientTargets {
		filePath := filepath.Join(targetHome, target.RelativePath)
		if _, err := os.Stat(filePath); err == nil {
			if hasClientMCPNodeWithKey(filePath, target.serversKey()) {
				fmt.Fprintf(out, "Client %-25s ENABLED  (%s)\n", target.Name+":", filePath)
			} else {
				fmt.Fprintf(out, "Client %-25s DISABLED (%s)\n", target.Name+":", filePath)
			}
		}
	}

	pids := findRunningMCPPids()
	if len(pids) > 0 {
		fmt.Fprintf(out, "Daemon listener:  RUNNING (PID: %v)\n", pids)
	} else {
		fmt.Fprintln(out, "Daemon listener:  STOPPED")
	}
	return nil
}

// Stop invia SIGTERM a tutti i processi `eggs mcp start` attivi.
func Stop(out io.Writer) error {
	pids := findRunningMCPPids()
	if len(pids) == 0 {
		fmt.Fprintln(out, "Nessun processo 'eggs mcp start' attivo.")
		return nil
	}
	for _, pid := range pids {
		if proc, err := os.FindProcess(pid); err == nil {
			_ = proc.Signal(syscall.SIGTERM)
			fmt.Fprintf(out, "==> Inviato SIGTERM al server MCP (PID %d)\n", pid)
		}
	}
	return nil
}

func detectTargetUserHome() (string, string, int, int) {
	if sudoUser := strings.TrimSpace(os.Getenv("SUDO_USER")); sudoUser != "" && sudoUser != "root" {
		if u, err := user.Lookup(sudoUser); err == nil {
			uid, _ := strconv.Atoi(u.Uid)
			gid, _ := strconv.Atoi(u.Gid)
			return sudoUser, u.HomeDir, uid, gid
		}
	}
	if cur, err := user.Current(); err == nil {
		uid, _ := strconv.Atoi(cur.Uid)
		gid, _ := strconv.Atoi(cur.Gid)
		return cur.Username, cur.HomeDir, uid, gid
	}
	home, _ := os.UserHomeDir()
	return "root", home, os.Getuid(), os.Getgid()
}

func upsertClientMCPNode(filePath string, node map[string]interface{}) bool {
	ok, err := upsertClientMCPNodeWithKey(filePath, "mcpServers", node)
	return err == nil && ok
}

// upsertClientMCPNodeWithKey aggiorna o inserisce il server "penguins-eggs" sotto la chiave serversKey.
// Se il file esiste già ed è non vuoto ma non è JSON standard valido (es. JSONC con commenti //),
// restituisce errore senza MAI sovrascrivere il file dell'utente.
func upsertClientMCPNodeWithKey(filePath, serversKey string, node map[string]interface{}) (bool, error) {
	if serversKey == "" {
		serversKey = "mcpServers"
	}
	dataMap := make(map[string]interface{})
	if content, err := os.ReadFile(filePath); err == nil {
		trimmed := bytes.TrimSpace(content)
		if len(trimmed) > 0 {
			if jErr := json.Unmarshal(trimmed, &dataMap); jErr != nil {
				return false, fmt.Errorf("JSON non standard o con commenti (%w)", jErr)
			}
		}
	} else if !os.IsNotExist(err) {
		return false, err
	}

	if existing, exists := dataMap[serversKey]; exists && existing != nil {
		if _, ok := existing.(map[string]interface{}); !ok {
			return false, fmt.Errorf("chiave %q esistente ma non oggetto JSON", serversKey)
		}
	}

	servers, ok := dataMap[serversKey].(map[string]interface{})
	if !ok {
		servers = make(map[string]interface{})
	}
	servers["penguins-eggs"] = node
	dataMap[serversKey] = servers

	encoded, err := json.MarshalIndent(dataMap, "", "  ")
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(filePath, append(encoded, '\n'), 0644); err != nil {
		return false, err
	}
	return true, nil
}

func removeClientMCPNode(filePath string) bool {
	return removeClientMCPNodeWithKey(filePath, "mcpServers")
}

func removeClientMCPNodeWithKey(filePath, serversKey string) bool {
	if serversKey == "" {
		serversKey = "mcpServers"
	}
	content, err := os.ReadFile(filePath)
	if err != nil || len(bytes.TrimSpace(content)) == 0 {
		return false
	}
	dataMap := make(map[string]interface{})
	if err := json.Unmarshal(content, &dataMap); err != nil {
		return false
	}
	servers, ok := dataMap[serversKey].(map[string]interface{})
	if !ok {
		return false
	}
	if _, exists := servers["penguins-eggs"]; !exists {
		return false
	}
	delete(servers, "penguins-eggs")
	dataMap[serversKey] = servers

	encoded, err := json.MarshalIndent(dataMap, "", "  ")
	if err != nil {
		return false
	}
	return os.WriteFile(filePath, append(encoded, '\n'), 0644) == nil
}

func hasClientMCPNode(filePath string) bool {
	return hasClientMCPNodeWithKey(filePath, "mcpServers")
}

func hasClientMCPNodeWithKey(filePath, serversKey string) bool {
	if serversKey == "" {
		serversKey = "mcpServers"
	}
	content, err := os.ReadFile(filePath)
	if err != nil {
		return false
	}
	dataMap := make(map[string]interface{})
	if err := json.Unmarshal(content, &dataMap); err != nil {
		return false
	}
	servers, ok := dataMap[serversKey].(map[string]interface{})
	if !ok {
		return false
	}
	_, exists := servers["penguins-eggs"]
	return exists
}

// findRunningMCPPids ispeziona /proc/<pid>/cmdline in Go puro senza dipendere da pgrep.
func findRunningMCPPids() []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	selfPID := os.Getpid()
	var pids []int
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, convErr := strconv.Atoi(e.Name())
		if convErr != nil || pid == selfPID {
			continue
		}
		raw, rErr := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if rErr != nil || len(raw) == 0 {
			continue
		}
		parts := bytes.Split(bytes.TrimRight(raw, "\x00"), []byte{0})
		for i := 0; i+1 < len(parts); i++ {
			if string(parts[i]) == "mcp" && string(parts[i+1]) == "start" {
				pids = append(pids, pid)
				break
			}
		}
	}
	return pids
}
