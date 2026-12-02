// Package mcp handles writing the Claude Desktop MCP config for the
// @xns-cloud/relayer-mcp npx package (AC-9).
package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// MCPServerEntry is the entry written under mcpServers in the Claude Desktop config.
// Key: "relayer" (Coordinator override — matches E1's product name, NOT "xns-relayer").
const MCPServerKey = "relayer"

// MCPServerEntry is the npx config block for @xns-cloud/relayer-mcp.
// No env block — the MCP self-configures at runtime (Builder Warning B2).
type MCPServerEntry struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

// claudeDesktopConfig is the top-level shape of the Claude Desktop config file.
type claudeDesktopConfig struct {
	MCPServers map[string]json.RawMessage `json:"mcpServers"`
}

// ConfigPath returns the platform-appropriate path to the Claude Desktop config file.
func ConfigPath() (string, error) {
	switch runtime.GOOS {
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot determine home directory: %w", err)
		}
		return filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json"), nil
	case "windows":
		appdata := os.Getenv("APPDATA")
		if appdata == "" {
			return "", fmt.Errorf("%%APPDATA%% not set")
		}
		return filepath.Join(appdata, "Claude", "claude_desktop_config.json"), nil
	default:
		// Linux and other POSIX
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot determine home directory: %w", err)
		}
		return filepath.Join(home, ".config", "claude", "mcp.json"), nil
	}
}

// EntryJSON returns the JSON block for the mcpServers.relayer entry.
func EntryJSON() (string, error) {
	entry := MCPServerEntry{
		Command: "npx",
		Args:    []string{"@xns-cloud/relayer-mcp@latest"},
	}
	outer := map[string]any{
		"mcpServers": map[string]any{
			MCPServerKey: entry,
		},
	}
	data, err := json.MarshalIndent(outer, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshalling MCP entry: %w", err)
	}
	return string(data), nil
}

// minNodeMajor is the oldest Node.js major version the MCP package runs on.
const minNodeMajor = 24

// errNodeTooOld is returned when node is absent, unreadable or too old.
var errNodeTooOld = fmt.Errorf("xns mcp install requires Node.js %d or newer. Install from https://nodejs.org and re-run", minNodeMajor)

// CheckNodeVersion verifies that `node` is present and its major version is
// at least minNodeMajor. Returns errNodeTooOld otherwise.
func CheckNodeVersion() error {
	out, err := exec.Command("node", "--version").Output()
	if err != nil {
		return errNodeTooOld
	}

	ver := strings.TrimSpace(string(out))
	// Format: "v24.0.0"
	ver = strings.TrimPrefix(ver, "v")
	parts := strings.SplitN(ver, ".", 2)
	major, err := strconv.Atoi(parts[0])
	if err != nil || major < minNodeMajor {
		return errNodeTooOld
	}
	return nil
}

// WriteConfig merges the relayer MCP entry into the Claude Desktop config file.
// Pre-existing top-level keys (e.g. globalShortcut, theme) and pre-existing
// mcpServers entries are preserved. File is created if absent.
// configPath is the path to write (use ConfigPath() for the platform default).
func WriteConfig(configPath string) error {
	// Use map[string]json.RawMessage as the outer container so that unknown
	// top-level keys (globalShortcut, theme, …) survive the round-trip.
	topLevel := make(map[string]json.RawMessage)

	// Read existing config if present.
	if data, err := os.ReadFile(configPath); err == nil {
		if len(bytes.TrimSpace(data)) > 0 {
			if jsonErr := json.Unmarshal(data, &topLevel); jsonErr != nil {
				return fmt.Errorf("parsing existing Claude config at %s: %w", configPath, jsonErr)
			}
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("reading Claude config: %w", err)
	}

	// Decode the existing mcpServers map (may be absent).
	mcpServers := make(map[string]json.RawMessage)
	if raw, ok := topLevel["mcpServers"]; ok {
		if jsonErr := json.Unmarshal(raw, &mcpServers); jsonErr != nil {
			return fmt.Errorf("parsing existing mcpServers: %w", jsonErr)
		}
	}

	// Write the relayer entry (upsert — overwrite existing relayer key if present).
	entry := MCPServerEntry{
		Command: "npx",
		Args:    []string{"@xns-cloud/relayer-mcp@latest"},
	}
	entryData, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("marshalling MCP entry: %w", err)
	}
	mcpServers[MCPServerKey] = json.RawMessage(entryData)

	// Re-encode mcpServers back into the top-level map.
	mcpData, err := json.Marshal(mcpServers)
	if err != nil {
		return fmt.Errorf("marshalling mcpServers: %w", err)
	}
	topLevel["mcpServers"] = json.RawMessage(mcpData)

	// Serialise the full config (all top-level keys preserved).
	out, err := json.MarshalIndent(topLevel, "", "  ")
	if err != nil {
		return fmt.Errorf("marshalling Claude config: %w", err)
	}

	// Ensure parent directory exists.
	if err := os.MkdirAll(filepath.Dir(configPath), 0750); err != nil {
		return fmt.Errorf("creating config directory: %w", err)
	}

	// Atomic write: write to a temp file in the same directory then rename.
	tmp := configPath + ".tmp"
	if err := os.WriteFile(tmp, out, 0644); err != nil {
		return fmt.Errorf("writing Claude config (tmp): %w", err)
	}
	defer func() { _ = os.Remove(tmp) }() // clean up on rename failure
	if err := os.Rename(tmp, configPath); err != nil {
		return fmt.Errorf("installing Claude config: %w", err)
	}
	return nil
}
