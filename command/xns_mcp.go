package command

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/urfave/cli/v2"

	"gitlab.com/scpcorp/xns-s5cmd/internal/credentials"
	"gitlab.com/scpcorp/xns-s5cmd/internal/mcp"
)

// mcpResult is the --json output shape for xns mcp install.
type mcpResult struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// NewMCPCommand returns the `xns mcp` top-level command (AC-9/AC-10).
func NewMCPCommand() *cli.Command {
	return &cli.Command{
		Name:      "mcp",
		HelpName:  "mcp",
		Usage:     "manage Claude Desktop MCP configuration",
		ArgsUsage: " ",
		Subcommands: []*cli.Command{
			newMCPInstallCommand(),
		},
	}
}

func newMCPInstallCommand() *cli.Command {
	return &cli.Command{
		Name:      "install",
		HelpName:  "mcp install",
		Usage:     "write @xns-cloud/relayer-mcp npx config to Claude Desktop",
		ArgsUsage: " ",
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:  "json",
				Usage: "emit JSON output",
			},
			&cli.BoolFlag{
				Name:  "print-config",
				Usage: "print the MCP config block to stdout without writing (no Node check)",
			},
		},
		Action: runMCPInstall,
	}
}

func runMCPInstall(c *cli.Context) error {
	printJSON := jsonFromContext(c)
	printConfig := c.Bool("print-config")

	// --print-config: print block without writing, without Node check.
	if printConfig {
		block, err := mcp.EntryJSON()
		if err != nil {
			return emitMCPResult(printJSON, false, "",
				fmt.Sprintf("building config block: %v", err))
		}
		fmt.Println(block)
		return nil
	}

	// AC-10: check credentials present before anything else.
	_, err := credentials.Load()
	if err != nil {
		if errors.Is(err, credentials.ErrNoCredentials) {
			return emitMCPResult(printJSON, false, "",
				"No XNS credentials found — run `xns auth login` first")
		}
		return emitMCPResult(printJSON, false, "",
			fmt.Sprintf("reading credentials: %v", err))
	}

	// AC-9: Node.js preflight.
	if err := mcp.CheckNodeVersion(); err != nil {
		return emitMCPResult(printJSON, false, "", err.Error())
	}

	// Determine platform config path.
	configPath, err := mcp.ConfigPath()
	if err != nil {
		return emitMCPResult(printJSON, false, "",
			fmt.Sprintf("determining Claude config path: %v", err))
	}

	// Write/merge the config.
	if err := mcp.WriteConfig(configPath); err != nil {
		return emitMCPResult(printJSON, false, "",
			fmt.Sprintf("writing Claude config: %v", err))
	}

	return emitMCPResult(printJSON, true,
		fmt.Sprintf("MCP config written to %s — restart Claude Desktop to apply.", configPath), "")
}

func emitMCPResult(printJSON bool, success bool, message, errMsg string) error {
	if printJSON {
		result := mcpResult{Success: success, Message: message, Error: errMsg}
		data, _ := json.Marshal(result)
		fmt.Println(string(data))
	} else {
		if success {
			fmt.Println(message)
		} else {
			fmt.Fprintln(os.Stderr, errMsg)
		}
	}
	if !success {
		return cli.Exit("", 1)
	}
	return nil
}
