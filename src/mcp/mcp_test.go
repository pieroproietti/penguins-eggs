package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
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
		t.Fatalf("srv.Start failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 JSON-RPC responses (notification must not produce a response), got %d:\n%s", len(lines), out.String())
	}

	var initResp JSONRPCResponse
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil {
		t.Fatalf("invalid init JSON: %v", err)
	}
	for _, expectedTool := range []string{"eggs_detect", "eggs_prerequisites", "eggs_produce", "eggs_sysinstall", "eggs_tools", "chef"} {
		if !strings.Contains(lines[1], expectedTool) {
			t.Errorf("tools/list missing %s: %s", expectedTool, lines[1])
		}
	}
	for _, expectedRes := range []string{"eggs://config", "eggs://status", "eggs://status-json"} {
		if !strings.Contains(lines[2], expectedRes) {
			t.Errorf("resources/list missing %s: %s", expectedRes, lines[2])
		}
	}
	if !strings.Contains(lines[3], "resourceTemplates") {
		t.Errorf("invalid resources/templates/list response: %s", lines[3])
	}
}

func TestClientMCPConfigUpsertAndRemove(t *testing.T) {
	cfgFile := filepath.Join(t.TempDir(), "mcp_config.json")
	if err := os.WriteFile(cfgFile, []byte(`{"mcpServers":{"other":{"command":"foo"}}}`), 0644); err != nil {
		t.Fatal(err)
	}
	node := map[string]interface{}{"command": "/usr/local/bin/eggs", "args": []string{"mcp", "start"}}

	if !upsertClientMCPNode(cfgFile, node) {
		t.Fatal("upsertClientMCPNode failed")
	}
	if !hasClientMCPNode(cfgFile) {
		t.Fatal("hasClientMCPNode should have returned true")
	}

	raw, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"other"`) {
		t.Fatalf("upsertClientMCPNode removed other existing servers: %s", string(raw))
	}

	if !removeClientMCPNode(cfgFile) {
		t.Fatal("removeClientMCPNode failed")
	}
	if hasClientMCPNode(cfgFile) {
		t.Fatal("hasClientMCPNode should have returned false after removal")
	}
}

func TestClientMCPConfigPreservesJSONCAndZedSchema(t *testing.T) {
	tmp := t.TempDir()

	// 1. File with JSONC comments (typical for Zed settings.json): MUST NEVER be overwritten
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
		t.Fatalf("expected non-destructive error on JSONC file, got ok=%v err=%v", ok, uErr)
	}
	afterJSONC, err := os.ReadFile(jsoncFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterJSONC) != origJSONC {
		t.Fatalf("user's JSONC file was modified!\nexpected:\n%s\ngot:\n%s", origJSONC, string(afterJSONC))
	}

	// 2. Valid Zed JSON file: uses context_servers and command.path
	zedJSONFile := filepath.Join(tmp, "zed_valid.json")
	if err := os.WriteFile(zedJSONFile, []byte(`{"theme":"One Dark"}`), 0644); err != nil {
		t.Fatal(err)
	}
	ok, uErr = upsertClientMCPNodeWithKey(zedJSONFile, zedTarget.serversKey(), zedTarget.buildNode("/usr/local/bin/eggs"))
	if !ok || uErr != nil {
		t.Fatalf("valid Zed JSON upsert failed: ok=%v err=%v", ok, uErr)
	}
	if !hasClientMCPNodeWithKey(zedJSONFile, "context_servers") {
		t.Fatal("hasClientMCPNodeWithKey(context_servers) should have returned true")
	}
	rawZed, _ := os.ReadFile(zedJSONFile)
	if !strings.Contains(string(rawZed), `"theme": "One Dark"`) || !strings.Contains(string(rawZed), `"path": "/usr/local/bin/eggs"`) {
		t.Fatalf("unexpected Zed config content:\n%s", string(rawZed))
	}
	if !removeClientMCPNodeWithKey(zedJSONFile, "context_servers") {
		t.Fatal("removeClientMCPNodeWithKey(context_servers) failed")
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
		t.Fatalf("expected ~/.gemini/config to be created for primary user: %v", err)
	}

	// For secondary /root without a pre-existing ~/.gemini, must not create unnecessary directories
	ensureAntigravityConfigDir(rootHome, false, 0, 0)
	if _, err := os.Stat(filepath.Join(rootHome, ".gemini")); !os.IsNotExist(err) {
		t.Fatalf("should not have created /root/.gemini when absent")
	}

	// Reject root, ALL, empty, or malformed usernames for MCP sudoers
	for _, badUser := range []string{"", "root", "ALL", "nobody", "bad user", "../artisan"} {
		if _, err := buildSudoersContent(badUser, "/usr/local/bin/eggs"); err == nil {
			t.Errorf("buildSudoersContent(%q) should have been rejected", badUser)
		}
	}

	sudoers, err := buildSudoersContent("artisan", "/usr/local/bin/eggs", "/tmp/go-build12345/b001/exe/cmd", "/opt/custom/eggs", "/path with spaces/eggs")
	if err != nil {
		t.Fatalf("buildSudoersContent(artisan) failed: %v", err)
	}
	if strings.Contains(sudoers, "ALL ALL=") {
		t.Fatalf("sudoers rule must be scoped to target user, not ALL:\n%s", sudoers)
	}
	if !strings.Contains(sudoers, "artisan ALL=(root) NOPASSWD:") {
		t.Errorf("expected 'artisan ALL=(root) NOPASSWD:' in sudoers:\n%s", sudoers)
	}
	if strings.Count(sudoers, "/usr/local/bin/eggs") != 1 {
		t.Errorf("duplicate /usr/local/bin/eggs in sudoers:\n%s", sudoers)
	}
	if strings.Contains(sudoers, "go-build") || strings.Contains(sudoers, "with spaces") {
		t.Errorf("ephemeral or unsafe path leaked into sudoers:\n%s", sudoers)
	}
	if !strings.Contains(sudoers, "/opt/custom/eggs") || !strings.Contains(sudoers, "/usr/local/bin/chef") {
		t.Errorf("missing /opt/custom/eggs or /usr/local/bin/chef in sudoers:\n%s", sudoers)
	}

	// Verify atomic visudo validation: failed validation must never create/overwrite destination
	sudoersDest := filepath.Join(t.TempDir(), "sudoers.d", "penguins-eggs-mcp")
	err = writeAndValidateSudoersAtomic(sudoersDest, "BROKEN SUDOERS\n", func(string) error {
		return fmt.Errorf("visudo syntax error")
	})
	if err == nil {
		t.Fatal("expected writeAndValidateSudoersAtomic to fail when validator fails")
	}
	if _, statErr := os.Lstat(sudoersDest); !os.IsNotExist(statErr) {
		t.Fatalf("invalid sudoers file was installed despite failing validation")
	}

	// Validated content must be installed atomically with 0440 permissions
	var validatedPath string
	err = writeAndValidateSudoersAtomic(sudoersDest, sudoers, func(tmpPath string) error {
		validatedPath = tmpPath
		st, sErr := os.Stat(tmpPath)
		if sErr != nil {
			return sErr
		}
		if st.Mode().Perm() != 0440 {
			return fmt.Errorf("temp file perm = %04o, want 0440", st.Mode().Perm())
		}
		return nil
	})
	if err != nil || validatedPath == "" {
		t.Fatalf("writeAndValidateSudoersAtomic valid install failed: %v", err)
	}
	st, err := os.Stat(sudoersDest)
	if err != nil || st.Mode().Perm() != 0440 {
		t.Fatalf("installed sudoers stat = (%v, %v), want perm 0440", st, err)
	}
}

func TestBuildToolCommandAndSudoRules(t *testing.T) {
	// 1. eggs_detect --json without sudo
	tgt, sudo, args, rpcErr := buildToolCommand(ToolCallParams{
		Name:      "eggs_detect",
		Arguments: map[string]interface{}{"json": true, "root": "testdata/roots/debian"},
	})
	if rpcErr != nil || tgt != targetEggs || sudo {
		t.Fatalf("unexpected eggs_detect result: tgt=%v sudo=%v err=%v", tgt, sudo, rpcErr)
	}
	if want := []string{"detect", "--json", "testdata/roots/debian"}; !reflect.DeepEqual(args, want) {
		t.Errorf("args = %v, want %v", args, want)
	}

	// 2. eggs_prerequisites dry-run vs install
	_, sudo, args, rpcErr = buildToolCommand(ToolCallParams{Name: "eggs_prerequisites"})
	if rpcErr != nil || sudo || !reflect.DeepEqual(args, []string{"prerequisites", "--dry-run"}) {
		t.Errorf("unexpected eggs_prerequisites check: sudo=%v args=%v err=%v", sudo, args, rpcErr)
	}
	_, sudo, args, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "eggs_prerequisites",
		Arguments: map[string]interface{}{"install": true},
	})
	if rpcErr != nil || !sudo || !reflect.DeepEqual(args, []string{"prerequisites", "-y"}) {
		t.Errorf("unexpected eggs_prerequisites install: sudo=%v args=%v err=%v", sudo, args, rpcErr)
	}

	// 3. eggs_produce: clone and crypted are mutually exclusive
	_, _, _, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "eggs_produce",
		Arguments: map[string]interface{}{"clone": true, "crypted": true},
	})
	if rpcErr == nil || rpcErr.Code != ErrCodeInvalidParams {
		t.Errorf("expected ErrCodeInvalidParams for clone+crypted, got %v", rpcErr)
	}

	// 4. eggs_sysinstall: block interactive Krill TUI over MCP, allow unattended
	_, _, _, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "eggs_sysinstall",
		Arguments: map[string]interface{}{"installer": "krill"},
	})
	if rpcErr == nil || rpcErr.Code != ErrCodeInvalidParams {
		t.Errorf("expected ErrCodeInvalidParams for interactive krill over MCP, got %v", rpcErr)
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
		t.Errorf("unexpected unattended eggs_sysinstall: sudo=%v args=%v err=%v", sudo, args, rpcErr)
	}

	// 5. chef tool script mode (without sudo), target override, and legacy chef_cook alias
	tgt, sudo, args, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "chef",
		Arguments: map[string]interface{}{"recipe": "base", "script": true},
	})
	if rpcErr != nil || tgt != targetChef || sudo || !reflect.DeepEqual(args, []string{"--script", "base"}) {
		t.Errorf("unexpected chef script: tgt=%v sudo=%v args=%v err=%v", tgt, sudo, args, rpcErr)
	}

	tgt, sudo, args, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "chef",
		Arguments: map[string]interface{}{"recipe": "base", "script": true, "target": "apk:openrc"},
	})
	if rpcErr != nil || tgt != targetChef || sudo || !reflect.DeepEqual(args, []string{"--script", "--target", "apk:openrc", "base"}) {
		t.Errorf("unexpected chef target script: tgt=%v sudo=%v args=%v err=%v", tgt, sudo, args, rpcErr)
	}

	tgt, sudo, args, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "chef_cook",
		Arguments: map[string]interface{}{"recipe": "base", "script": true},
	})
	if rpcErr != nil || tgt != targetChef || sudo || !reflect.DeepEqual(args, []string{"--script", "base"}) {
		t.Errorf("unexpected legacy chef_cook alias: tgt=%v sudo=%v args=%v err=%v", tgt, sudo, args, rpcErr)
	}

	// 6. eggs_exec: quote parsing, selective sudo, and mcp recursion block
	_, sudo, args, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "eggs_exec",
		Arguments: map[string]interface{}{"command": `tools grub40 "/home/eggs/my live.iso"`},
	})
	if rpcErr != nil || sudo || !reflect.DeepEqual(args, []string{"tools", "grub40", "/home/eggs/my live.iso"}) {
		t.Errorf("unexpected quoted eggs_exec grub40: sudo=%v args=%v err=%v", sudo, args, rpcErr)
	}

	_, sudo, _, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "eggs_exec",
		Arguments: map[string]interface{}{"command": "export iso --clean"},
	})
	if rpcErr != nil || sudo {
		t.Errorf("eggs_exec export must not force sudo: sudo=%v err=%v", sudo, rpcErr)
	}

	_, sudo, _, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "eggs_exec",
		Arguments: map[string]interface{}{"command": "config --json"},
	})
	if rpcErr != nil || sudo {
		t.Errorf("eggs_exec 'config --json' must not force sudo: sudo=%v err=%v", sudo, rpcErr)
	}

	_, _, _, rpcErr = buildToolCommand(ToolCallParams{
		Name:      "eggs_exec",
		Arguments: map[string]interface{}{"command": "mcp start"},
	})
	if rpcErr == nil {
		t.Error("expected recursive 'eggs mcp' invocation to be rejected")
	}
}
