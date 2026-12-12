package mcp

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPInitializeAndToolsList(t *testing.T) {
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"resources/list"}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	srv := NewServerWithIO("26.12.9-test", strings.NewReader(input), &out)
	if err := srv.Start(); err != nil {
		t.Fatalf("srv.Start fallita: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("attese 3 risposte JSON-RPC (la notifica non deve produrre risposta), ottenute %d:\n%s", len(lines), out.String())
	}

	var initResp JSONRPCResponse
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil {
		t.Fatalf("json init non valido: %v", err)
	}
	if !strings.Contains(lines[1], "eggs_produce") || !strings.Contains(lines[1], "eggs_tools") {
		t.Errorf("tools/list priva dei tool attesi: %s", lines[1])
	}
	if !strings.Contains(lines[2], "eggs://config") {
		t.Errorf("resources/list priva di eggs://config: %s", lines[2])
	}
}

func TestClientMCPConfigUpsertAndRemove(t *testing.T) {
	cfgFile := filepath.Join(t.TempDir(), "mcp.json")
	node := map[string]interface{}{"command": "/usr/bin/eggs", "args": []string{"mcp", "start"}}

	if !upsertClientMCPNode(cfgFile, node) {
		t.Fatal("upsertClientMCPNode fallita")
	}
	if !hasClientMCPNode(cfgFile) {
		t.Fatal("hasClientMCPNode doveva restituire true")
	}
	if !removeClientMCPNode(cfgFile) {
		t.Fatal("removeClientMCPNode fallita")
	}
	if hasClientMCPNode(cfgFile) {
		t.Fatal("hasClientMCPNode doveva restituire false dopo rimozione")
	}
}
