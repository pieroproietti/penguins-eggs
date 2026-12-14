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

// ClientConfigTarget describes a supported MCP client JSON configuration file.
type ClientConfigTarget struct {
	Name         string
	RelativePath string
	ServersKey   string // Default: "mcpServers" (e.g. "context_servers" for Zed)
	UseZedSchema bool   // Zed expects {"command": {"path": ..., "args": [...]}}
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

// buildSudoersContent generates the contents of /etc/sudoers.d/penguins-eggs-mcp,
// deduplicating standard paths and excluding temporary (e.g. /tmp/go-build*) or unsafe binaries.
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

// ensureAntigravityConfigDir ensures that ~/.gemini/config exists (with proper ownership),
// so Antigravity IDE and Antigravity CLI immediately detect mcp_config.json.
func ensureAntigravityConfigDir(homeDir string, isPrimaryUser bool, uid, gid int) {
	geminiDir := filepath.Join(homeDir, ".gemini")
	geminiExisted := true
	if _, err := os.Stat(geminiDir); os.IsNotExist(err) {
		if !isPrimaryUser {
			// For secondary /root, only create config if /root/.gemini already exists.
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

// Enable configures the NOPASSWD sudoers rule and registers the MCP server in detected AI clients.
func Enable(out io.Writer) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("mcp enable requires root privileges (run: sudo eggs mcp enable)")
	}

	eggsBin := ResolveEggsBinaryPath()
	chefBin := ResolveChefBinaryPath()
	sudoersContent := buildSudoersContent(eggsBin, chefBin)
	if err := os.WriteFile(mcpSudoersPath, []byte(sudoersContent), 0440); err != nil {
		return fmt.Errorf("failed to write %s: %w", mcpSudoersPath, err)
	}
	fmt.Fprintf(out, "==> Created sudoers rule: %s\n", mcpSudoersPath)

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
					fmt.Fprintf(out, "==> Skipped %s (%s): %v (existing file preserved)\n", target.Name, filePath, uErr)
					continue
				}
				if ok {
					if isPrimary && uid != 0 {
						_ = os.Chown(filePath, uid, gid)
					}
					fmt.Fprintf(out, "==> Configured MCP in %s (%s)\n", target.Name, filePath)
					configured++
				}
			}
		}
	}

	fmt.Fprintf(out, "==> penguins-eggs MCP enabled for %s (%d client(s) updated).\n", targetUser, configured)
	return nil
}

// Disable removes the sudoers rule and the penguins-eggs entry from client JSON files.
func Disable(out io.Writer) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("mcp disable requires root privileges (run: sudo eggs mcp disable)")
	}

	if err := os.Remove(mcpSudoersPath); err == nil {
		fmt.Fprintf(out, "==> Removed sudoers rule: %s\n", mcpSudoersPath)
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
				fmt.Fprintf(out, "==> Removed MCP from %s (%s)\n", target.Name, filePath)
			}
		}
	}

	fmt.Fprintln(out, "==> penguins-eggs MCP disabled.")
	return nil
}

// Status prints the status of sudoers, client configurations, and running `eggs mcp start` daemon processes.
func Status(out io.Writer) error {
	fmt.Fprintln(out, "=== penguins-eggs MCP Status ===")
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

// Stop sends SIGTERM to all active `eggs mcp start` processes.
func Stop(out io.Writer) error {
	pids := findRunningMCPPids()
	if len(pids) == 0 {
		fmt.Fprintln(out, "No active 'eggs mcp start' process found.")
		return nil
	}
	for _, pid := range pids {
		if proc, err := os.FindProcess(pid); err == nil {
			_ = proc.Signal(syscall.SIGTERM)
			fmt.Fprintf(out, "==> Sent SIGTERM to MCP server (PID %d)\n", pid)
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

// upsertClientMCPNodeWithKey inserts or updates the "penguins-eggs" server under serversKey.
// If the file already exists and is non-empty but not valid standard JSON (e.g. JSONC with // comments),
// it returns an error without EVER overwriting the user's file.
func upsertClientMCPNodeWithKey(filePath, serversKey string, node map[string]interface{}) (bool, error) {
	if serversKey == "" {
		serversKey = "mcpServers"
	}
	dataMap := make(map[string]interface{})
	if content, err := os.ReadFile(filePath); err == nil {
		trimmed := bytes.TrimSpace(content)
		if len(trimmed) > 0 {
			if jErr := json.Unmarshal(trimmed, &dataMap); jErr != nil {
				return false, fmt.Errorf("non-standard JSON or contains comments (%w)", jErr)
			}
		}
	} else if !os.IsNotExist(err) {
		return false, err
	}

	if existing, exists := dataMap[serversKey]; exists && existing != nil {
		if _, ok := existing.(map[string]interface{}); !ok {
			return false, fmt.Errorf("key %q exists but is not a JSON object", serversKey)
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

// findRunningMCPPids inspects /proc/<pid>/cmdline in pure Go without relying on pgrep.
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
