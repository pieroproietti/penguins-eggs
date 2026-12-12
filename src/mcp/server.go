package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"penguins-eggs/src/config"
)

// Server gestisce il daemon JSON-RPC 2.0 MCP su Stdio (stdin/stdout).
type Server struct {
	version string
	in      io.Reader
	out     io.Writer
}

// NewServer crea una nuova istanza MCP su os.Stdin / os.Stdout.
func NewServer(version string) *Server {
	return &Server{
		version: version,
		in:      os.Stdin,
		out:     os.Stdout,
	}
}

// NewServerWithIO permette ai test unitari di iniettare stream dedicati.
func NewServerWithIO(version string, in io.Reader, out io.Writer) *Server {
	return &Server{
		version: version,
		in:      in,
		out:     out,
	}
}

// Start avvia il loop di ascolto JSON-RPC 2.0 newline-delimited.
func (s *Server) Start() error {
	reader := bufio.NewReader(s.in)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			lineStr := strings.TrimSpace(string(line))
			if lineStr != "" {
				var req JSONRPCRequest
				if jErr := json.Unmarshal([]byte(lineStr), &req); jErr != nil {
					s.sendError(nil, ErrCodeParseError, "Parse error: "+jErr.Error())
				} else {
					s.handleRequest(&req)
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func (s *Server) sendResponse(resp JSONRPCResponse) {
	data, err := json.Marshal(resp)
	if err != nil {
		return
	}
	_, _ = s.out.Write(append(data, '\n'))
	if f, ok := s.out.(*os.File); ok {
		_ = f.Sync()
	}
}

func (s *Server) sendError(id interface{}, code int, message string) {
	s.sendResponse(JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &JSONRPCError{
			Code:    code,
			Message: message,
		},
	})
}

func (s *Server) handleRequest(req *JSONRPCRequest) {
	if req.ID == nil {
		// Notifiche JSON-RPC (es. notifications/initialized)
		return
	}

	switch req.Method {
	case "initialize":
		s.sendResponse(JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: InitializeResult{
				ProtocolVersion: "2024-11-05",
				Capabilities: ServerCapabilities{
					Tools:     map[string]interface{}{},
					Resources: map[string]interface{}{},
				},
				ServerInfo: ServerInfo{
					Name:    "penguins-eggs",
					Version: s.version,
				},
			},
		})

	case "ping":
		s.sendResponse(JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]interface{}{},
		})

	case "tools/list":
		s.handleToolsList(req.ID)

	case "tools/call":
		s.handleToolCall(req.ID, req.Params)

	case "resources/list":
		s.handleResourcesList(req.ID)

	case "resources/read":
		s.handleResourceRead(req.ID, req.Params)

	default:
		s.sendError(req.ID, ErrCodeMethodNotFound, fmt.Sprintf("Method '%s' not found", req.Method))
	}
}

func (s *Server) handleToolsList(id interface{}) {
	tools := []Tool{
		{
			Name:        "eggs_detect",
			Description: "Inspect system profile (package manager, live initramfs driver, boot parameters, network and storage)",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"root": {Type: "string", Description: "Optional root directory to inspect (defaults to /)"},
				},
			},
		},
		{
			Name:        "eggs_produce",
			Description: "Produce a live bootable ISO image from the running system (eggs produce)",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"clone":       {Type: "boolean", Description: "Preserve users and /home directory"},
					"crypted":     {Type: "boolean", Description: "Preserve users and /home inside a LUKS2-encrypted live container (Debian/Devuan)"},
					"compression": {Type: "string", Description: "Compression algorithm: zstd, xz, gzip"},
					"path":        {Type: "string", Description: "Working directory path (default /home/eggs)"},
					"target_dir":  {Type: "string", Description: "Optional target directory for output ISO"},
					"dry_run":     {Type: "boolean", Description: "Run preflight verification only without mounting"},
				},
			},
		},
		{
			Name:        "eggs_sysinstall",
			Description: "Install live system environment permanently to local disk storage (eggs sysinstall)",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"installer":  {Type: "string", Description: "Installer engine: krill (TUI) or calamares (GUI)", Enum: []string{"krill", "calamares"}},
					"unattended": {Type: "boolean", Description: "Run unattended non-interactive installation (krill only)"},
					"dry_run":    {Type: "boolean", Description: "Validate installation plan without modifying disks"},
				},
			},
		},
		{
			Name:        "eggs_export",
			Description: "Export ISO, eggs-setup installer package, or logs to remote Proxmox storage (eggs export)",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"target": {Type: "string", Description: "Export target: iso, pkg, or log", Enum: []string{"iso", "pkg", "log"}},
					"clean":  {Type: "boolean", Description: "Clean previous artifacts on remote server first"},
					"all":    {Type: "boolean", Description: "Export eggs-setup packages for all available architectures (pkg target only)"},
				},
				Required: []string{"target"},
			},
		},
		{
			Name:        "eggs_tools",
			Description: "Execute penguins-eggs system utilities: clean, grub40, repo, skel (eggs tools)",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"tool": {Type: "string", Description: "Subcommand: clean, grub40, repo, skel", Enum: []string{"clean", "grub40", "repo", "skel"}},
					"args": {Type: "string", Description: "Space-separated extra arguments for the tool"},
				},
				Required: []string{"tool"},
			},
		},
		{
			Name:        "eggs_destroy",
			Description: "Safely unmount temporary filesystems via Eternit and purge the remaster nest (eggs destroy)",
			InputSchema: InputSchema{
				Type:       "object",
				Properties: map[string]Property{},
			},
		},
		{
			Name:        "eggs_version",
			Description: "Get penguins-eggs version info (eggs version)",
			InputSchema: InputSchema{
				Type:       "object",
				Properties: map[string]Property{},
			},
		},
		{
			Name:        "eggs_exec",
			Description: "Execute an eggs CLI subcommand directly",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"command": {Type: "string", Description: "Arguments string to pass to eggs, e.g. 'produce --dry-run'"},
				},
				Required: []string{"command"},
			},
		},
	}

	s.sendResponse(JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  ToolsListResult{Tools: tools},
	})
}

func (s *Server) handleToolCall(id interface{}, rawParams json.RawMessage) {
	var params ToolCallParams
	if err := json.Unmarshal(rawParams, &params); err != nil {
		s.sendError(id, ErrCodeInvalidParams, "Invalid params: "+err.Error())
		return
	}

	needSudo := false
	var args []string

	switch params.Name {
	case "eggs_detect":
		args = []string{"detect"}
		if root, ok := params.Arguments["root"].(string); ok && strings.TrimSpace(root) != "" {
			args = append(args, strings.TrimSpace(root))
		}

	case "eggs_produce":
		args = []string{"produce", "-y"}
		dry, _ := params.Arguments["dry_run"].(bool)
		if dry {
			args = append(args, "--dry-run")
		} else {
			needSudo = true
		}
		if clone, _ := params.Arguments["clone"].(bool); clone {
			args = append(args, "--clone")
		}
		if crypted, _ := params.Arguments["crypted"].(bool); crypted {
			args = append(args, "--crypted")
		}
		if comp, _ := params.Arguments["compression"].(string); comp != "" {
			args = append(args, "--compression", comp)
		}
		if p, _ := params.Arguments["path"].(string); p != "" {
			args = append(args, "--work-dir", p)
		}
		if td, _ := params.Arguments["target_dir"].(string); td != "" {
			args = append(args, "--target-dir", td)
		}

	case "eggs_sysinstall":
		args = []string{"sysinstall"}
		if inst, _ := params.Arguments["installer"].(string); inst != "" {
			args = append(args, inst)
		}
		if unatt, _ := params.Arguments["unattended"].(bool); unatt {
			args = append(args, "--unattended")
		}
		dry, _ := params.Arguments["dry_run"].(bool)
		if dry {
			args = append(args, "--dry-run")
		} else {
			needSudo = true
		}

	case "eggs_export":
		target, _ := params.Arguments["target"].(string)
		if target == "" {
			s.sendError(id, ErrCodeInvalidParams, "Missing required argument 'target'")
			return
		}
		args = []string{"export", target}
		if cl, _ := params.Arguments["clean"].(bool); cl {
			args = append(args, "--clean")
		}
		if all, _ := params.Arguments["all"].(bool); all && target == "pkg" {
			args = append(args, "--all")
		}

	case "eggs_tools":
		tool, _ := params.Arguments["tool"].(string)
		if tool == "" {
			s.sendError(id, ErrCodeInvalidParams, "Missing required argument 'tool'")
			return
		}
		args = []string{"tools", tool}
		if extra, _ := params.Arguments["args"].(string); strings.TrimSpace(extra) != "" {
			args = append(args, strings.Fields(extra)...)
		}
		// 'tools grub40' senza --write gira come utente normale
		if tool != "grub40" || containsArg(args, "--write") || containsArg(args, "-w") {
			needSudo = true
		}

	case "eggs_destroy":
		args = []string{"destroy"}
		needSudo = true

	case "eggs_version":
		args = []string{"version"}

	case "eggs_exec":
		rawCmd, _ := params.Arguments["command"].(string)
		fields := strings.Fields(rawCmd)
		if len(fields) == 0 {
			s.sendError(id, ErrCodeInvalidParams, "Empty 'command'")
			return
		}
		args = fields
		if fields[0] != "version" && fields[0] != "detect" && fields[0] != "completion" && !containsArg(fields, "--dry-run") {
			needSudo = true
		}

	default:
		s.sendError(id, ErrCodeInvalidParams, fmt.Sprintf("Unknown tool '%s'", params.Name))
		return
	}

	out, err := runEggsCommand(needSudo, args...)
	s.sendResponse(JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: ToolCallResult{
			Content: []ContentItem{{Type: "text", Text: out}},
			IsError: err != nil,
		},
	})
}

func (s *Server) handleResourcesList(id interface{}) {
	resources := []Resource{
		{
			URI:         "eggs://config",
			Name:        "Penguins Eggs Configuration",
			Description: "Custom configuration file (/etc/penguins-eggs.d/custom.yaml)",
			MimeType:    "text/plain",
		},
		{
			URI:         "eggs://exclude-list",
			Name:        "Custom Exclude List",
			Description: "Custom SquashFS exclusions (/etc/penguins-eggs.d/custom.exclude.list)",
			MimeType:    "text/plain",
		},
		{
			URI:         "eggs://version",
			Name:        "Penguins Eggs Version Info",
			Description: "Runtime version and build info",
			MimeType:    "text/plain",
		},
		{
			URI:         "eggs://status",
			Name:        "System Remaster Status",
			Description: "Detected drivers, boot parameters, live status and storage",
			MimeType:    "text/plain",
		},
		{
			URI:         "eggs://log",
			Name:        "Penguins Eggs Log",
			Description: "Execution log (/var/log/penguins-eggs.log)",
			MimeType:    "text/plain",
		},
	}

	s.sendResponse(JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  ResourcesListResult{Resources: resources},
	})
}

func (s *Server) handleResourceRead(id interface{}, rawParams json.RawMessage) {
	var params ResourceReadParams
	if err := json.Unmarshal(rawParams, &params); err != nil {
		s.sendError(id, ErrCodeInvalidParams, "Invalid params: "+err.Error())
		return
	}

	var text string
	switch params.URI {
	case "eggs://config":
		if content, err := os.ReadFile(config.CustomYAMLPath); err == nil {
			text = string(content)
		} else {
			text = fmt.Sprintf("File %s non ancora creato (usati valori di default).", config.CustomYAMLPath)
		}
	case "eggs://exclude-list":
		if content, err := os.ReadFile(config.CustomExcludePath); err == nil {
			text = string(content)
		} else {
			text = fmt.Sprintf("File %s non ancora creato.", config.CustomExcludePath)
		}
	case "eggs://version":
		text = fmt.Sprintf("penguins-eggs (eggs) %s\n", s.version)
	case "eggs://status":
		out, _ := runEggsCommand(false, "detect")
		text = out
	case "eggs://log":
		if content, err := os.ReadFile("/var/log/penguins-eggs.log"); err == nil {
			text = string(content)
		} else {
			text = "Nessun file /var/log/penguins-eggs.log presente."
		}
	default:
		s.sendError(id, ErrCodeInvalidParams, fmt.Sprintf("Resource URI '%s' not found", params.URI))
		return
	}

	s.sendResponse(JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: ResourceReadResult{
			Contents: []ResourceContent{{
				URI:      params.URI,
				MimeType: "text/plain",
				Text:     text,
			}},
		},
	})
}

func runEggsCommand(needSudo bool, args ...string) (string, error) {
	eggsBin := ResolveEggsBinaryPath()
	var cmd *exec.Cmd
	if needSudo && os.Geteuid() != 0 {
		sudoArgs := append([]string{"-n", eggsBin}, args...)
		cmd = exec.Command("sudo", sudoArgs...)
	} else {
		cmd = exec.Command(eggsBin, args...)
	}
	raw, err := cmd.CombinedOutput()
	return string(raw), err
}

func containsArg(args []string, target string) bool {
	for _, a := range args {
		if a == target {
			return true
		}
	}
	return false
}

// ResolveEggsBinaryPath individua l'eseguibile eggs attivo sul sistema.
func ResolveEggsBinaryPath() string {
	if exe, err := os.Executable(); err == nil && exe != "" {
		return exe
	}
	for _, p := range []string{"/usr/bin/eggs", "/usr/local/bin/eggs"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return "eggs"
}
