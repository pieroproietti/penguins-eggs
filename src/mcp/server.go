package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"penguins-eggs/src/config"
)

type commandTarget int

const (
	targetEggs commandTarget = iota
	targetChef
)

// Server handles the JSON-RPC 2.0 MCP daemon over stdio (stdin/stdout).
type Server struct {
	version string
	in      io.Reader
	out     io.Writer
}

// NewServer creates a new MCP server instance bound to os.Stdin / os.Stdout.
func NewServer(version string) *Server {
	return &Server{
		version: version,
		in:      os.Stdin,
		out:     os.Stdout,
	}
}

// NewServerWithIO allows unit tests to inject dedicated streams.
func NewServerWithIO(version string, in io.Reader, out io.Writer) *Server {
	return &Server{
		version: version,
		in:      in,
		out:     out,
	}
}

// Start runs the newline-delimited JSON-RPC 2.0 listening loop.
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
		// JSON-RPC notifications (e.g. notifications/initialized)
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

	case "resources/templates/list":
		s.sendResponse(JSONRPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]interface{}{"resourceTemplates": []interface{}{}},
		})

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
			Description: "Inspect system profile (package manager, live initramfs driver, SELinux status, boot parameters, missing prerequisites, network and storage)",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"root": {Type: "string", Description: "Optional root directory to inspect (defaults to /)"},
					"json": {Type: "boolean", Description: "Return structured JSON diagnostic report (--json)"},
				},
			},
		},
		{
			Name:        "eggs_prerequisites",
			Description: "Check or install host system packages required to produce a Live ISO (eggs prerequisites)",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"install": {Type: "boolean", Description: "Install missing packages non-interactively (-y); when false or omitted, only checks (--dry-run)"},
					"root":    {Type: "string", Description: "Optional alternate root directory to inspect read-only"},
				},
			},
		},
		{
			Name:        "eggs_produce",
			Description: "Produce a live bootable hybrid BIOS/UEFI ISO image from the running system (eggs produce)",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"clone":       {Type: "boolean", Description: "Preserve users and /home directory"},
					"crypted":     {Type: "boolean", Description: "Preserve users and /home inside a LUKS2-encrypted live container"},
					"compression": {Type: "string", Description: "Compression algorithm: zstd, xz, gzip", Enum: []string{"zstd", "xz", "gzip"}},
					"prefix":      {Type: "string", Description: "Optional custom ISO filename prefix override"},
					"label":       {Type: "string", Description: "Optional custom ISO9660 volume ID override (max 32 chars)"},
					"path":        {Type: "string", Description: "Working directory path (default /home/eggs)"},
					"target_dir":  {Type: "string", Description: "Optional target directory for output ISO"},
					"anonymous":   {Type: "boolean", Description: "Opt out of anonymous census telemetry"},
					"dry_run":     {Type: "boolean", Description: "Run preflight verification only without mounting or requiring root"},
				},
			},
		},
		{
			Name:        "eggs_sysinstall",
			Description: "Install live system environment permanently to local disk storage (eggs sysinstall)",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"installer":   {Type: "string", Description: "Installer engine: auto, krill (TUI/unattended), or calamares (GUI)", Enum: []string{"auto", "krill", "calamares"}},
					"unattended":  {Type: "boolean", Description: "Run unattended non-interactive installation (required for krill over MCP unless dry_run is true)"},
					"device":      {Type: "string", Description: "Target disk device for Krill (e.g. /dev/vda, /dev/sda)"},
					"fstype":      {Type: "string", Description: "Root filesystem for Krill: ext4, btrfs, xfs, f2fs", Enum: []string{"ext4", "btrfs", "xfs", "f2fs"}},
					"swap":        {Type: "string", Description: "Swap mode for Krill: none, small, suspend, file", Enum: []string{"none", "small", "suspend", "file"}},
					"hostname":    {Type: "string", Description: "Hostname for the installed system"},
					"no_poweroff": {Type: "boolean", Description: "Do not power off or reboot automatically after unattended install"},
					"dry_run":     {Type: "boolean", Description: "Validate installation plan without modifying disks"},
				},
			},
		},
		{
			Name:        "eggs_export",
			Description: "Export ISO, eggs-setup installer package, or logs to remote SSH/Proxmox storage (eggs export)",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"target": {Type: "string", Description: "Export target: iso, pkg, or log", Enum: []string{"iso", "pkg", "log"}},
					"clean":  {Type: "boolean", Description: "Clean previous artifacts on remote server first"},
					"all":    {Type: "boolean", Description: "Export eggs-setup packages for all available architectures (pkg target only)"},
					"host":   {Type: "string", Description: "Optional remote SSH user@host override (iso and pkg targets)"},
					"dest":   {Type: "string", Description: "Optional remote destination directory override (iso and pkg targets)"},
					"prefix": {Type: "string", Description: "Optional ISO filename prefix filter (iso target only)"},
				},
				Required: []string{"target"},
			},
		},
		{
			Name:        "eggs_tools",
			Description: "Execute penguins-eggs system utilities: clean, grub40, skel (eggs tools)",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"tool": {Type: "string", Description: "Subcommand: clean, grub40, skel", Enum: []string{"clean", "grub40", "skel"}},
					"args": {Type: "string", Description: "Optional extra arguments for the tool"},
				},
				Required: []string{"tool"},
			},
		},
		{
			Name:        "eggs_destroy",
			Description: "Safely unmount temporary filesystems via Eternit and purge the remaster nest (eggs destroy)",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"path": {Type: "string", Description: "Optional working directory to unmount and remove (defaults to configured work_dir)"},
				},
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
			Name:        "chef",
			Description: "Provision or customize the system using one or more declarative YAML recipes via penguins-chef (chef)",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"recipe": {Type: "string", Description: "Recipe name(s) or path(s), single or comma-separated (e.g. 'base', 'colibri,devel,calamares')"},
					"script": {Type: "boolean", Description: "Generate installation shell script (--script) without modifying the system"},
					"target": {Type: "string", Description: "Optional target profile (<pkg>[:<init>], e.g. 'apt', 'pacman', 'apk:openrc') when script is true"},
					"pull":   {Type: "boolean", Description: "Pull latest recipes into ~/.chef before cooking"},
				},
				Required: []string{"recipe"},
			},
		},
		{
			Name:        "eggs_exec",
			Description: "Execute an eggs CLI subcommand directly",
			InputSchema: InputSchema{
				Type: "object",
				Properties: map[string]Property{
					"command": {Type: "string", Description: "Arguments string to pass to eggs, e.g. 'produce --dry-run' or 'config --json'"},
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

func buildToolCommand(params ToolCallParams) (target commandTarget, needSudo bool, args []string, rpcErr *JSONRPCError) {
	target = targetEggs

	switch params.Name {
	case "eggs_detect":
		args = []string{"detect"}
		if asJSON, _ := params.Arguments["json"].(bool); asJSON {
			args = append(args, "--json")
		}
		if root, ok := params.Arguments["root"].(string); ok && strings.TrimSpace(root) != "" {
			args = append(args, strings.TrimSpace(root))
		}

	case "eggs_prerequisites":
		args = []string{"prerequisites"}
		root, _ := params.Arguments["root"].(string)
		root = strings.TrimSpace(root)
		install, _ := params.Arguments["install"].(bool)
		if root != "" && root != "/" {
			args = append(args, "--root", root)
		} else if install {
			args = append(args, "-y")
			needSudo = true
		} else {
			args = append(args, "--dry-run")
		}

	case "eggs_produce":
		clone, _ := params.Arguments["clone"].(bool)
		crypted, _ := params.Arguments["crypted"].(bool)
		if clone && crypted {
			return target, false, nil, &JSONRPCError{
				Code:    ErrCodeInvalidParams,
				Message: "Arguments 'clone' and 'crypted' are mutually exclusive",
			}
		}
		args = []string{"produce", "-y"}
		dry, _ := params.Arguments["dry_run"].(bool)
		if dry {
			args = append(args, "--dry-run")
		} else {
			needSudo = true
		}
		if clone {
			args = append(args, "--clone")
		}
		if crypted {
			args = append(args, "--crypted")
		}
		if comp, _ := params.Arguments["compression"].(string); strings.TrimSpace(comp) != "" {
			args = append(args, "--compression", strings.TrimSpace(comp))
		}
		if pref, _ := params.Arguments["prefix"].(string); strings.TrimSpace(pref) != "" {
			args = append(args, "--prefix", strings.TrimSpace(pref))
		}
		if lbl, _ := params.Arguments["label"].(string); strings.TrimSpace(lbl) != "" {
			args = append(args, "--label", strings.TrimSpace(lbl))
		}
		if p, _ := params.Arguments["path"].(string); strings.TrimSpace(p) != "" {
			args = append(args, "--work-dir", strings.TrimSpace(p))
		}
		if td, _ := params.Arguments["target_dir"].(string); strings.TrimSpace(td) != "" {
			args = append(args, "--target-dir", strings.TrimSpace(td))
		}
		if anon, _ := params.Arguments["anonymous"].(bool); anon {
			args = append(args, "--anonymous")
		}

	case "eggs_sysinstall":
		inst := strings.ToLower(strings.TrimSpace(stringArg(params.Arguments, "installer")))
		unatt, _ := params.Arguments["unattended"].(bool)
		dry, _ := params.Arguments["dry_run"].(bool)

		if !dry && !unatt && inst != "calamares" {
			return target, false, nil, &JSONRPCError{
				Code:    ErrCodeInvalidParams,
				Message: "Non-interactive MCP execution of krill requires 'dry_run: true' or 'unattended: true' (interactive TUI cannot run over MCP stdio)",
			}
		}

		args = []string{"sysinstall"}
		if inst != "" {
			args = append(args, inst)
		}
		if unatt {
			args = append(args, "--unattended", "--no-countdown")
		}
		if dev := strings.TrimSpace(stringArg(params.Arguments, "device")); dev != "" {
			args = append(args, "--device", dev)
		}
		if fst := strings.TrimSpace(stringArg(params.Arguments, "fstype")); fst != "" {
			args = append(args, "--fstype", fst)
		}
		if sw := strings.TrimSpace(stringArg(params.Arguments, "swap")); sw != "" {
			args = append(args, "--swap", sw)
		}
		if hn := strings.TrimSpace(stringArg(params.Arguments, "hostname")); hn != "" {
			args = append(args, "--hostname", hn)
		}
		if noPow, _ := params.Arguments["no_poweroff"].(bool); noPow {
			args = append(args, "--no-poweroff")
		}
		if dry {
			args = append(args, "--dry-run")
		} else {
			needSudo = true
		}

	case "eggs_export":
		targetArg := strings.TrimSpace(stringArg(params.Arguments, "target"))
		if targetArg == "" {
			return target, false, nil, &JSONRPCError{
				Code:    ErrCodeInvalidParams,
				Message: "Missing required argument 'target'",
			}
		}
		args = []string{"export", targetArg}
		if cl, _ := params.Arguments["clean"].(bool); cl {
			args = append(args, "--clean")
		}
		if all, _ := params.Arguments["all"].(bool); all && targetArg == "pkg" {
			args = append(args, "--all")
		}
		if host := strings.TrimSpace(stringArg(params.Arguments, "host")); host != "" && (targetArg == "iso" || targetArg == "pkg") {
			args = append(args, "--host", host)
		}
		if dest := strings.TrimSpace(stringArg(params.Arguments, "dest")); dest != "" && (targetArg == "iso" || targetArg == "pkg") {
			args = append(args, "--dest", dest)
		}
		if pref := strings.TrimSpace(stringArg(params.Arguments, "prefix")); pref != "" && targetArg == "iso" {
			args = append(args, "--prefix", pref)
		}

	case "eggs_tools":
		tool := strings.TrimSpace(stringArg(params.Arguments, "tool"))
		if tool == "" {
			return target, false, nil, &JSONRPCError{
				Code:    ErrCodeInvalidParams,
				Message: "Missing required argument 'tool'",
			}
		}
		args = []string{"tools", tool}
		if extra := strings.TrimSpace(stringArg(params.Arguments, "args")); extra != "" {
			extraFields, err := splitCommandArgs(extra)
			if err != nil {
				return target, false, nil, &JSONRPCError{
					Code:    ErrCodeInvalidParams,
					Message: "Invalid 'args': " + err.Error(),
				}
			}
			args = append(args, extraFields...)
		}
		// 'tools grub40' without --write/-w runs as an unprivileged user
		if tool != "grub40" || containsArg(args, "--write") || containsArg(args, "-w") {
			needSudo = true
		}

	case "eggs_destroy":
		args = []string{"destroy"}
		if p := strings.TrimSpace(stringArg(params.Arguments, "path")); p != "" {
			args = append(args, "--work-dir", p)
		}
		needSudo = true

	case "eggs_version":
		args = []string{"version"}

	case "chef", "chef_cook":
		recipe := strings.TrimSpace(stringArg(params.Arguments, "recipe"))
		if recipe == "" {
			return target, false, nil, &JSONRPCError{
				Code:    ErrCodeInvalidParams,
				Message: "Missing required argument 'recipe'",
			}
		}
		target = targetChef
		args = nil
		scriptMode, _ := params.Arguments["script"].(bool)
		dryLegacy, _ := params.Arguments["dry_run"].(bool)
		if scriptMode || dryLegacy {
			args = append(args, "--script")
			targetProf := strings.TrimSpace(stringArg(params.Arguments, "target"))
			if targetProf == "" {
				pkg := strings.TrimSpace(stringArg(params.Arguments, "pkg"))
				initSys := strings.TrimSpace(stringArg(params.Arguments, "init"))
				switch {
				case pkg != "" && initSys != "":
					targetProf = pkg + ":" + initSys
				case pkg != "":
					targetProf = pkg
				case initSys != "":
					targetProf = ":" + initSys
				}
			}
			if targetProf != "" {
				args = append(args, "--target", targetProf)
			}
		} else {
			needSudo = true
		}
		if pull, _ := params.Arguments["pull"].(bool); pull {
			args = append(args, "--pull")
		}
		if !strings.Contains(recipe, "/") && !strings.Contains(recipe, "\\") && strings.ContainsAny(recipe, " \t") {
			args = append(args, strings.Fields(recipe)...)
		} else {
			args = append(args, recipe)
		}

	case "eggs_exec":
		rawCmd := stringArg(params.Arguments, "command")
		fields, err := splitCommandArgs(rawCmd)
		if err != nil {
			return target, false, nil, &JSONRPCError{
				Code:    ErrCodeInvalidParams,
				Message: "Invalid 'command': " + err.Error(),
			}
		}
		if len(fields) == 0 {
			return target, false, nil, &JSONRPCError{
				Code:    ErrCodeInvalidParams,
				Message: "Empty 'command'",
			}
		}
		if fields[0] == "mcp" {
			return target, false, nil, &JSONRPCError{
				Code:    ErrCodeInvalidParams,
				Message: "Recursive 'eggs mcp' invocation is not permitted via eggs_exec",
			}
		}
		args = fields
		needSudo = eggsSubcommandNeedsSudo(fields)

	default:
		return target, false, nil, &JSONRPCError{
			Code:    ErrCodeInvalidParams,
			Message: fmt.Sprintf("Unknown tool '%s'", params.Name),
		}
	}

	return target, needSudo, args, nil
}

func (s *Server) handleToolCall(id interface{}, rawParams json.RawMessage) {
	var params ToolCallParams
	if err := json.Unmarshal(rawParams, &params); err != nil {
		s.sendError(id, ErrCodeInvalidParams, "Invalid params: "+err.Error())
		return
	}

	target, needSudo, args, rpcErr := buildToolCommand(params)
	if rpcErr != nil {
		s.sendError(id, rpcErr.Code, rpcErr.Message)
		return
	}

	out, err := runTargetCommand(target, needSudo, args...)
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
			Description: "Detected drivers, boot parameters, live status and storage (human-readable)",
			MimeType:    "text/plain",
		},
		{
			URI:         "eggs://status-json",
			Name:        "System Remaster Status (JSON)",
			Description: "Structured JSON report from 'eggs detect --json'",
			MimeType:    "application/json",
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

	mimeType := "text/plain"
	var text string
	switch params.URI {
	case "eggs://config":
		if content, err := os.ReadFile(config.CustomYAMLPath); err == nil {
			text = string(content)
		} else {
			text = fmt.Sprintf("File %s has not been created yet (using default values).", config.CustomYAMLPath)
		}
	case "eggs://exclude-list":
		if content, err := os.ReadFile(config.CustomExcludePath); err == nil {
			text = string(content)
		} else {
			text = fmt.Sprintf("File %s has not been created yet.", config.CustomExcludePath)
		}
	case "eggs://version":
		text = fmt.Sprintf("penguins-eggs (eggs) %s\n", s.version)
	case "eggs://status":
		out, _ := runEggsCommand(false, "detect")
		text = out
	case "eggs://status-json":
		mimeType = "application/json"
		out, _ := runEggsCommand(false, "detect", "--json")
		text = out
	case "eggs://log":
		if content, err := os.ReadFile("/var/log/penguins-eggs.log"); err == nil {
			text = string(content)
		} else {
			text = "No /var/log/penguins-eggs.log file found."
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
				MimeType: mimeType,
				Text:     text,
			}},
		},
	})
}

func runEggsCommand(needSudo bool, args ...string) (string, error) {
	return runTargetCommand(targetEggs, needSudo, args...)
}

func runTargetCommand(target commandTarget, needSudo bool, args ...string) (string, error) {
	binPath := ResolveEggsBinaryPath()
	if target == targetChef {
		binPath = ResolveChefBinaryPath()
	}

	var cmd *exec.Cmd
	if needSudo && os.Geteuid() != 0 {
		sudoArgs := append([]string{"-n", binPath}, args...)
		cmd = exec.Command("sudo", sudoArgs...)
	} else {
		cmd = exec.Command(binPath, args...)
	}
	raw, err := cmd.CombinedOutput()
	return string(raw), err
}

func stringArg(args map[string]interface{}, key string) string {
	v, _ := args[key].(string)
	return v
}

func containsArg(args []string, target string) bool {
	for _, a := range args {
		if a == target {
			return true
		}
	}
	return false
}

// eggsSubcommandNeedsSudo determines whether an eggs subcommand invoked via eggs_exec requires root privileges.
func eggsSubcommandNeedsSudo(fields []string) bool {
	if len(fields) == 0 {
		return false
	}
	if containsArg(fields, "--dry-run") || containsArg(fields, "-h") || containsArg(fields, "--help") {
		return false
	}

	switch fields[0] {
	case "version", "-v", "--version", "help", "detect", "status", "completion", "export":
		return false
	case "config":
		if containsArg(fields, "--json") && !containsArg(fields, "--set") && !containsArg(fields, "--reset") {
			return false
		}
		return true
	case "prerequisites", "deps":
		if containsArg(fields, "--root") {
			return false
		}
		return containsArg(fields, "-y") || containsArg(fields, "--yes")
	case "tools":
		if len(fields) >= 2 && fields[1] == "grub40" && !containsArg(fields, "--write") && !containsArg(fields, "-w") {
			return false
		}
		return true
	default:
		return true
	}
}

// splitCommandArgs splits a command string while respecting single quotes, double quotes, and backslash escapes.
func splitCommandArgs(input string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inToken := false
	var quote rune
	escaped := false

	for _, r := range input {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			inToken = true
			continue
		}
		if r == '\\' && quote != '\'' {
			escaped = true
			inToken = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			continue
		}
		if r == '\'' || r == '"' {
			quote = r
			inToken = true
			continue
		}
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
			continue
		}
		cur.WriteRune(r)
		inToken = true
	}

	if escaped {
		return nil, fmt.Errorf("trailing escape backslash")
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote %c", quote)
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args, nil
}

func isEphemeralBinaryPath(p string) bool {
	if p == "" {
		return true
	}
	clean := filepath.Clean(p)
	tmpDir := filepath.Clean(os.TempDir())
	if clean == tmpDir || strings.HasPrefix(clean, tmpDir+string(filepath.Separator)) {
		return true
	}
	if strings.HasPrefix(clean, "/tmp/") || strings.Contains(clean, "/go-build") || strings.HasSuffix(clean, ".test") {
		return true
	}
	return false
}

// ResolveEggsBinaryPath locates the active installed eggs binary on the system,
// avoiding ephemeral temporary build binaries (/tmp/go-build* or *.test).
func ResolveEggsBinaryPath() string {
	var rawExe string
	if exe, err := os.Executable(); err == nil && exe != "" {
		if resolved, rErr := filepath.EvalSymlinks(exe); rErr == nil && resolved != "" {
			exe = resolved
		}
		rawExe = exe
		if !isEphemeralBinaryPath(exe) && filepath.Base(exe) == "eggs" {
			return exe
		}
	}
	for _, p := range []string{"/usr/local/bin/eggs", "/usr/bin/eggs"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if lp, err := exec.LookPath("eggs"); err == nil && lp != "" && !isEphemeralBinaryPath(lp) {
		return lp
	}
	if rawExe != "" && !strings.HasSuffix(rawExe, ".test") {
		return rawExe
	}
	return "/usr/local/bin/eggs"
}

// ResolveChefBinaryPath locates the installed chef binary next to eggs or in PATH.
func ResolveChefBinaryPath() string {
	eggsBin := ResolveEggsBinaryPath()
	if filepath.IsAbs(eggsBin) {
		sibling := filepath.Join(filepath.Dir(eggsBin), "chef")
		if st, err := os.Stat(sibling); err == nil && !st.IsDir() && !isEphemeralBinaryPath(sibling) {
			return sibling
		}
	}
	for _, p := range []string{"/usr/local/bin/chef", "/usr/bin/chef"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if lp, err := exec.LookPath("chef"); err == nil && lp != "" && !isEphemeralBinaryPath(lp) {
		return lp
	}
	return "chef"
}
