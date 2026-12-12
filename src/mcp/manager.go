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
}

var defaultClientTargets = []ClientConfigTarget{
	{Name: "Antigravity Global", RelativePath: ".gemini/config/mcp_config.json"},
	{Name: "Antigravity CLI", RelativePath: ".config/antigravity/mcp.json"},
	{Name: "Claude Desktop", RelativePath: ".config/Claude/claude_desktop_config.json"},
	{Name: "Roo-Cline (VSCode Server)", RelativePath: ".vscode-server/data/User/globalStorage/rooveterinaryinc.roo-cline/settings/cline_mcp_settings.json"},
	{Name: "Roo-Cline (VSCode Local)", RelativePath: ".config/Code/User/globalStorage/rooveterinaryinc.roo-cline/settings/cline_mcp_settings.json"},
	{Name: "Cursor Editor", RelativePath: ".cursor/mcp.json"},
	{Name: "Zed Editor", RelativePath: ".config/zed/settings.json"},
}

const mcpSudoersPath = "/etc/sudoers.d/penguins-eggs-mcp"

// Enable configura la regola sudoers NOPASSWD e registra il server MCP nei client AI rilevati.
func Enable(out io.Writer) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("mcp enable richiede privilegi di root (esegui: sudo eggs mcp enable)")
	}

	eggsBin := ResolveEggsBinaryPath()
	sudoersContent := fmt.Sprintf("# penguins-eggs MCP passwordless sudo access\nALL ALL=(ALL) NOPASSWD: /usr/bin/eggs, /usr/local/bin/eggs, %s\n", eggsBin)
	if err := os.WriteFile(mcpSudoersPath, []byte(sudoersContent), 0440); err != nil {
		return fmt.Errorf("scrittura %s fallita: %w", mcpSudoersPath, err)
	}
	fmt.Fprintf(out, "==> Regola sudoers creata: %s\n", mcpSudoersPath)

	targetUser, targetHome, uid, gid := detectTargetUserHome()
	mcpNode := map[string]interface{}{
		"command": eggsBin,
		"args":    []string{"mcp", "start"},
	}

	homes := []string{targetHome}
	if targetHome != "/root" {
		homes = append(homes, "/root")
	}

	configured := 0
	for _, homeDir := range homes {
		agDir := filepath.Join(homeDir, ".config", "antigravity")
		if _, err := os.Stat(agDir); os.IsNotExist(err) {
			_ = os.MkdirAll(agDir, 0755)
			if homeDir == targetHome && uid != 0 {
				_ = os.Chown(filepath.Dir(agDir), uid, gid)
				_ = os.Chown(agDir, uid, gid)
			}
		}

		for _, target := range defaultClientTargets {
			filePath := filepath.Join(homeDir, target.RelativePath)
			if st, err := os.Stat(filepath.Dir(filePath)); err == nil && st.IsDir() {
				if upsertClientMCPNode(filePath, mcpNode) {
					if homeDir == targetHome && uid != 0 {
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
			if removeClientMCPNode(filePath) {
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
			if hasClientMCPNode(filePath) {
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
	dataMap := make(map[string]interface{})
	if content, err := os.ReadFile(filePath); err == nil && len(content) > 0 {
		_ = json.Unmarshal(content, &dataMap)
	}
	servers, ok := dataMap["mcpServers"].(map[string]interface{})
	if !ok {
		servers = make(map[string]interface{})
	}
	servers["penguins-eggs"] = node
	dataMap["mcpServers"] = servers

	encoded, err := json.MarshalIndent(dataMap, "", "  ")
	if err != nil {
		return false
	}
	return os.WriteFile(filePath, append(encoded, '\n'), 0644) == nil
}

func removeClientMCPNode(filePath string) bool {
	content, err := os.ReadFile(filePath)
	if err != nil || len(content) == 0 {
		return false
	}
	dataMap := make(map[string]interface{})
	if err := json.Unmarshal(content, &dataMap); err != nil {
		return false
	}
	servers, ok := dataMap["mcpServers"].(map[string]interface{})
	if !ok {
		return false
	}
	if _, exists := servers["penguins-eggs"]; !exists {
		return false
	}
	delete(servers, "penguins-eggs")
	dataMap["mcpServers"] = servers

	encoded, err := json.MarshalIndent(dataMap, "", "  ")
	if err != nil {
		return false
	}
	return os.WriteFile(filePath, append(encoded, '\n'), 0644) == nil
}

func hasClientMCPNode(filePath string) bool {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return false
	}
	dataMap := make(map[string]interface{})
	if err := json.Unmarshal(content, &dataMap); err != nil {
		return false
	}
	servers, ok := dataMap["mcpServers"].(map[string]interface{})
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
