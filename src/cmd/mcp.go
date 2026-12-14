package main

import (
	"fmt"
	"os"

	"penguins-eggs/src/mcp"
)

func runMCP(args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printMCPUsage()
		return 0
	}

	sub := args[0]
	var err error
	switch sub {
	case "start":
		err = mcp.NewServer(AppVersion).Start()
	case "stop":
		err = mcp.Stop(os.Stdout)
	case "status":
		err = mcp.Status(os.Stdout)
	case "enable":
		err = mcp.Enable(os.Stdout)
	case "disable":
		err = mcp.Disable(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "Unknown mcp command %q\n\n", sub)
		printMCPUsage()
		return 2
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error in mcp %s: %v\n", sub, err)
		return 1
	}
	return 0
}

func printMCPUsage() {
	fmt.Println(`Model Context Protocol (MCP) server management for AI agents

Usage:
  eggs mcp [command]

Available Commands:
  disable     Remove penguins-eggs MCP server configuration and sudoers permissions
  enable      Provision penguins-eggs MCP server configuration and sudoers permissions
  start       Start the penguins-eggs MCP JSON-RPC server daemon (Stdio mode)
  status      Check the status of penguins-eggs MCP server integration
  stop        Stop active penguins-eggs MCP server background processes`)
}
