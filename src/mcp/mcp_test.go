package mcp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMCPInitializeAndToolsList(t *testing.T) {
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"resources/templates/list"}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	srv := NewServerWithIO("26.12.9-test", strings.NewReader(input), &out)
	if err := srv.Start(); err != nil {
		t.Fatalf("srv.Start fallita: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("attese 4 risposte JSON-RPC (la notifica non deve produrre risposta), ottenute %d:\n%s", len(lines), out.String())
	}

	var initResp JSONRPCResponse
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil {
		t.Fatalf("json init non valido: %v", err)
	}
	for _, expectedTool := range []string{"eggs_detect", "eggs_prerequisites", "eggs_produce", "eggs_sysinstall", "eggs_tools", "chef_cook"} {
		if !strings.Contains(lines[1], expectedTool) {
			t.Errorf("tools/list priva di %s: %s", expectedTool, lines[1])
		}
	}
	for _, expectedRes := range []string{"eggs://config", "eggs://status", "eggs://status-json"} {
		if !strings.Contains(lines[2], expectedRes) {
			t.Errorf("resources/list priva di %s: %s", expectedRes, lines[2])
		}
	}
	if !strings.Contains(lines[3], "resourceTemplates") {
		t.Errorf("resources/templates/list non valida: %s", lines[3])
	}
}

func TestClientMCPConfigUpsertAndRemove(t *testing.T) {
	cfgFile := filepath.Join(t.TempDir(), "mcp_config.json")
	if err := os.WriteFile(cfgFile, []byte(`{"mcpServers":{"other":{"command":"foo"}}}`), 0644); err != nil {
		t.Fatal(err)
	}
	node := map[string]interface{}{"command": "/usr/local/bin/eggs", "args": []string{"mcp", "start"}}

	if !upsertClientMCPNode(cfgFile, node) {
		t.Fatal("upsertClientMCPNode fallita")
	}
	if !hasClientMCPNode(cfgFile) {
		t.Fatal("hasClientMCPNode doveva restituire true")
	}

	raw, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"other"`) {
		t.Fatalf("upsertClientMCPNode ha rimosso altri server esistenti: %s", string(raw))
	}

	if !removeClientMCPNode(cfgFile) {
		t.Fatal("removeClientMCPNode fallita")
	}
	if hasClientMCPNode(cfgFile) {
		t.Fatal("hasClientMCPNode doveva restituire false dopo rimozione")
	}
}

func TestClientMCPConfigPreservesJSONCAndZedSchema(t *testing.T) {
	tmp := t.TempDir()

	// 1. File con commenti JSONC (tipico di Zed settings.json): NON deve mai essere sovrascritto
	jsoncFile := filepath.Join(tmp, "zed_jsonc.json")
	origJSONC := "// User Zed config with comments\n{\n  \"theme\": \"One Dark\"\n}\n"
	if err := os.WriteFile(jsoncFile, []byte(origJSONC), 0644); err != nil {
		t.Fatal(err)
	}

	zedTarget := ClientConfigTarget{
		Name:         "Zed Editor",
		RelativePath: ".config/zed/settings.json",
		ServersKey:   "context_servers",
		UseZedSchema: true,
	}
	ok, uErr := upsertClientMCPNodeWithKey(jsoncFile, zedTarget.serversKey(), zedTarget.buildNode("/usr/local/bin/eggs"))
	if ok || uErr == nil {
		t.Fatalf("atteso errore non distruttivo su file JSONC, ottenuto ok=%v err=%v", ok, uErr)
	}
	afterJSONC, err := os.ReadFile(jsoncFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterJSONC) != origJSONC {
		t.Fatalf("il file JSONC dell'utente è stato alterato!\natteso:\n%s\nottenuto:\n%s", origJSONC, string(afterJSONC))
	}

	// 2. File Zed JSON valido: usa context_servers e command.path
	zedJSONFile := filepath.Join(tmp, "zed_valid.json")
	if err := os.WriteFile(zedJSONFile, []byte(`{"theme":"One Dark"}`), 0644); err != nil {
		t.Fatal(err)
	}
	ok, uErr = upsertClientMCPNodeWithKey(zedJSONFile, zedTarget.serversKey(), zedTarget.buildNode("/usr/local/bin/eggs"))
	if !ok || uErr != nil {
		t.Fatalf("upsert Zed JSON valido fallita: ok=%v err=%v", ok, uErr)
	}
	if !hasClientMCPNodeWithKey(zedJSONFile, "context_servers") {
		t.Fatal("hasClientMCPNodeWithKey(context_servers) doveva restituire true")
	}
	rawZed, _ := os.ReadFile(zedJSONFile)
	if !strings.Contains(string(rawZed), `"theme": "One Dark"`) || !strings.Contains(string(rawZed), `"path": "/usr/local/bin/eggs"`) {
		t.Fatalf("contenuto Zed inatteso:\n%s", string(rawZed))
	}
	if !removeClientMCPNodeWithKey(zedJSONFile, "context_servers") {
		t.Fatal("removeClientMCPNodeWithKey(context_servers) fallita")
	}
}

func TestEnsureAntigravityConfigDirAndSudoers(t *testing.T) {
	userHome := filepath.Join(t.TempDir(), "user")
	rootHome := filepath.Join(t.TempDir(), "root")
	if err := os.MkdirAll(userHome, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rootHome, 0755); err != nil {
		t.Fatal(err)
	}

	ensureAntigravityConfigDir(userHome, true, 0, 0)
	if st, err := os.Stat(filepath.Join(userHome, ".gemini", "config")); err != nil || !st.IsDir() {
		t.Fatalf("attesa creazione ~/.gemini/config per l'utente primario: %v", err)
	}

	// Per /root secondario senza ~/.gemini preesistente non deve creare directory inutili
	ensureAntigravityConfigDir(rootHome, false, 0, 0)
	if _, err := os.Stat(filepath.Join(rootHome, ".gemini")); !os.IsNotExist(err) {
		t.Fatalf("non doveva creare /root/.gemini quando assente")
	}

	sudoers := buildSudoersContent("/usr/local/bin/eggs", "/tmp/go-build12345/b001/exe/cmd", "/opt/custom/eggs", "/percorso con spazi/eggs")
	if strings.Count(sudoers, "/usr/local/bin/eggs") != 1 {
		t.Errorf("duplicato /usr/local/bin/eggs in sudoers:\n%s", sudoers)
	}
	if strings.Contains(sudoers, "go-build") || strings.Contains(sudoers, "con spazi") {
		t.Errorf("percorso effimero o non sicuro finito in sudoers:\n%s", sudoers)
	}
	if !strings.Contains(sudoers, "/opt/custom/eggs") || !strings.Contains(sudoers, "/usr/local/bin/chef") {
		t.Errorf("mancano /opt/custom/eggs o /usr/local/bin/chef in sudoers:\n%s", sudoers)
	}
}

func TestBuildToolCommandAndSudoRules(t *testing.T) {
	// 1. eggs_detect --json senza sudo
	tgt, sudo, args, rpcErr := buildToolCommand(ToolCallParams{
		Name:      "eggs_detect",
		Arguments: map[string]interface{}{"json": true, "root": "testdata/roots/debian"},
	})
	if rpcErr != nil || tgt != targetEggs || sudo {
		t.Fatalf("eggs_detect inatteso: tgt=%v sudo=%v err=%v", tgt, sudo, rpcErr)
	}
	if want := []string{"detect", "--json", "testdata/roots/debian"}; !reflect.DeepEqual(args, want) {
		t.Errorf("args = %v, want %v", args, want)
	}

	// 2. eggs_prerequisites dry-run vs install
	_, sudo, args, rpcErr = buildToolCommand(ToolCallParams{Name: "eggs_prerequisites"})
	if rpcErr != nil || sudo || !reflect.DeepEqual(args, []string{"prerequisites", "--dry-run"}) {
		t.Errorf("eggs_prerequisites check inatteso: sudo=%v args=%v err=%v", sudo, args, rpcErr)
	}
	_, sudo, args, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "eggs_prerequisites",
		Arguments: map[string]interface{}{"install": true},
	})
	if rpcErr != nil || !sudo || !reflect.DeepEqual(args, []string{"prerequisites", "-y"}) {
		t.Errorf("eggs_prerequisites install inatteso: sudo=%v args=%v err=%v", sudo, args, rpcErr)
	}

	// 3. eggs_produce: clone e crypted mutuamente esclusivi
	_, _, _, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "eggs_produce",
		Arguments: map[string]interface{}{"clone": true, "crypted": true},
	})
	if rpcErr == nil || rpcErr.Code != ErrCodeInvalidParams {
		t.Errorf("atteso ErrCodeInvalidParams per clone+crypted, ottenuto %v", rpcErr)
	}

	// 4. eggs_sysinstall: blocca krill TUI interattiva su MCP, consente unattended
	_, _, _, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "eggs_sysinstall",
		Arguments: map[string]interface{}{"installer": "krill"},
	})
	if rpcErr == nil || rpcErr.Code != ErrCodeInvalidParams {
		t.Errorf("atteso ErrCodeInvalidParams per krill interattivo su MCP, ottenuto %v", rpcErr)
	}
	_, sudo, args, rpcErr = buildToolCommand(ToolCallParams{
		Name: "eggs_sysinstall",
		Arguments: map[string]interface{}{
			"installer":   "krill",
			"unattended":  true,
			"device":      "/dev/vda",
			"fstype":      "btrfs",
			"no_poweroff": true,
		},
	})
	wantSys := []string{"sysinstall", "krill", "--unattended", "--no-countdown", "--device", "/dev/vda", "--fstype", "btrfs", "--no-poweroff"}
	if rpcErr != nil || !sudo || !reflect.DeepEqual(args, wantSys) {
		t.Errorf("eggs_sysinstall unattended inatteso: sudo=%v args=%v err=%v", sudo, args, rpcErr)
	}

	// 5. chef_cook dry-run (senza sudo) e reale (con sudo)
	tgt, sudo, args, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "chef_cook",
		Arguments: map[string]interface{}{"recipe": "base", "dry_run": true},
	})
	if rpcErr != nil || tgt != targetChef || sudo || !reflect.DeepEqual(args, []string{"cook", "--dry-run", "base"}) {
		t.Errorf("chef_cook dry-run inatteso: tgt=%v sudo=%v args=%v err=%v", tgt, sudo, args, rpcErr)
	}

	// 6. eggs_exec: quote parsing, sudo selettivo e blocco ricorsione mcp
	_, sudo, args, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "eggs_exec",
		Arguments: map[string]interface{}{"command": `tools grub40 "/home/eggs/my live.iso"`},
	})
	if rpcErr != nil || sudo || !reflect.DeepEqual(args, []string{"tools", "grub40", "/home/eggs/my live.iso"}) {
		t.Errorf("eggs_exec grub40 con quote inatteso: sudo=%v args=%v err=%v", sudo, args, rpcErr)
	}

	_, sudo, _, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "eggs_exec",
		Arguments: map[string]interface{}{"command": "export iso --clean"},
	})
	if rpcErr != nil || sudo {
		t.Errorf("eggs_exec export non deve forzare sudo: sudo=%v err=%v", sudo, rpcErr)
	}

	_, sudo, _, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "eggs_exec",
		Arguments: map[string]interface{}{"command": "config --json"},
	})
	if rpcErr != nil || sudo {
		t.Errorf("eggs_exec 'config --json' non deve forzare sudo: sudo=%v err=%v", sudo, rpcErr)
	}

	_, _, _, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "eggs_exec",
		Arguments: map[string]interface{}{"command": "mcp start"},
	})
	if rpcErr == nil {
		t.Error("atteso rifiuto invocazione ricorsiva 'eggs mcp'")
	}
}
