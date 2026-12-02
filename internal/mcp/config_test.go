package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestFreshCreate: WriteConfig creates a new file with the relayer entry.
func TestFreshCreate(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "mcp.json")

	if err := WriteConfig(configPath); err != nil {
		t.Fatalf("WriteConfig failed: %v", err)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("reading config: %v", err)
	}

	var cfg claudeDesktopConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parsing config: %v", err)
	}

	if _, ok := cfg.MCPServers[MCPServerKey]; !ok {
		t.Errorf("expected mcpServers.%q key, not found; keys: %v", MCPServerKey, keys(cfg.MCPServers))
	}

	var entry MCPServerEntry
	if err := json.Unmarshal(cfg.MCPServers[MCPServerKey], &entry); err != nil {
		t.Fatalf("parsing entry: %v", err)
	}
	if entry.Command != "npx" {
		t.Errorf("expected command=npx, got %q", entry.Command)
	}
	if len(entry.Args) != 1 || entry.Args[0] != "@xns-cloud/relayer-mcp@latest" {
		t.Errorf("unexpected args: %v", entry.Args)
	}
}

// TestMergeNoClobber: WriteConfig preserves pre-existing mcpServers keys.
func TestMergeNoClobber(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "mcp.json")

	// Seed with an existing server entry.
	existing := map[string]any{
		"mcpServers": map[string]any{
			"other-server": map[string]any{
				"command": "python",
				"args":    []string{"server.py"},
			},
		},
	}
	data, _ := json.MarshalIndent(existing, "", "  ")
	os.WriteFile(configPath, data, 0644)

	if err := WriteConfig(configPath); err != nil {
		t.Fatalf("WriteConfig failed: %v", err)
	}

	result, _ := os.ReadFile(configPath)
	var cfg claudeDesktopConfig
	json.Unmarshal(result, &cfg)

	// Pre-existing key must still be present.
	if _, ok := cfg.MCPServers["other-server"]; !ok {
		t.Error("pre-existing other-server key was clobbered")
	}
	// Relayer key must be added.
	if _, ok := cfg.MCPServers[MCPServerKey]; !ok {
		t.Errorf("relayer key %q not written", MCPServerKey)
	}
}

// TestNoEnvBlock: the written entry must not contain an env key.
func TestNoEnvBlock(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "mcp.json")

	if err := WriteConfig(configPath); err != nil {
		t.Fatal(err)
	}

	data, _ := os.ReadFile(configPath)
	if strings.Contains(string(data), `"env"`) {
		t.Error("env block must not be written into Claude config")
	}
}

// nodeTooOldMessage is what CheckNodeVersion says whenever it refuses.
const nodeTooOldMessage = "xns mcp install requires Node.js 24 or newer. Install from https://nodejs.org and re-run"

// stubNode makes PATH hold only a folder with a `node` that prints version.
func stubNode(t *testing.T, version string) {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		if err := os.WriteFile(filepath.Join(dir, "node.bat"), []byte("@echo "+version+"\r\n"), 0755); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := os.WriteFile(filepath.Join(dir, "node"), []byte("#!/bin/sh\necho "+version+"\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

// TestNodePreflightV24: a node of version 24 passes the check.
func TestNodePreflightV24(t *testing.T) {
	stubNode(t, "v24.0.0")

	if err := CheckNodeVersion(); err != nil {
		t.Errorf("expected nil for node v24.0.0, got: %v", err)
	}
}

// TestNodePreflightV100: a three-digit major version passes the check, so the
// major is compared as a number, not as text.
func TestNodePreflightV100(t *testing.T) {
	stubNode(t, "v100.0.0")

	if err := CheckNodeVersion(); err != nil {
		t.Errorf("expected nil for node v100.0.0, got: %v", err)
	}
}

// TestNodePreflightRefused: an absent node, one older than 24, or one whose
// version output cannot be read is refused with the one sentence naming
// Node.js 24.
func TestNodePreflightRefused(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T)
	}{
		{"v23", func(t *testing.T) { stubNode(t, "v23.11.0") }},
		{"v20", func(t *testing.T) { stubNode(t, "v20.11.0") }},
		{"v9", func(t *testing.T) { stubNode(t, "v9.1.0") }},
		{"garbage", func(t *testing.T) { stubNode(t, "not-a-version") }},
		{"empty", func(t *testing.T) { stubNode(t, "") }},
		{"absent", func(t *testing.T) { t.Setenv("PATH", t.TempDir()) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup(t)

			err := CheckNodeVersion()
			if err == nil {
				t.Fatalf("expected an error for node %s", tc.name)
			}
			if err.Error() != nodeTooOldMessage {
				t.Errorf("got %q, want %q", err.Error(), nodeTooOldMessage)
			}
		})
	}
}

// TestPrintConfig: EntryJSON returns valid JSON with the expected shape.
func TestPrintConfig(t *testing.T) {
	block, err := EntryJSON()
	if err != nil {
		t.Fatalf("EntryJSON failed: %v", err)
	}

	var result map[string]any
	if err := json.Unmarshal([]byte(block), &result); err != nil {
		t.Fatalf("EntryJSON output is not valid JSON: %v", err)
	}

	servers, ok := result["mcpServers"].(map[string]any)
	if !ok {
		t.Fatal("missing mcpServers in EntryJSON output")
	}
	if _, ok := servers[MCPServerKey]; !ok {
		t.Errorf("missing %q in EntryJSON mcpServers", MCPServerKey)
	}
}

// TestMCPEntryExactKeys verifies the written entry contains exactly the keys
// "command" and "args" — no env block, no stray keys.
// TestNoEnvBlock checks for "env" via string search; this test checks the full
// key set structurally so any future stray key is caught.
func TestMCPEntryExactKeys(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "mcp.json")

	if err := WriteConfig(configPath); err != nil {
		t.Fatalf("WriteConfig failed: %v", err)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("reading config: %v", err)
	}

	var cfg claudeDesktopConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parsing config: %v", err)
	}

	raw, ok := cfg.MCPServers[MCPServerKey]
	if !ok {
		t.Fatalf("mcpServers.%q not found", MCPServerKey)
	}

	// Parse entry as generic map to count keys — catches any stray key the
	// MCPServerEntry struct doesn't define but JSON might round-trip anyway.
	var entryMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entryMap); err != nil {
		t.Fatalf("parsing entry as map: %v", err)
	}

	allowed := map[string]bool{"command": true, "args": true}
	if len(entryMap) != 2 {
		t.Errorf("expected exactly 2 keys in MCP entry (command, args), got %d: %v",
			len(entryMap), keys(entryMap))
	}
	for k := range entryMap {
		if !allowed[k] {
			t.Errorf("unexpected key %q in MCP entry — only command and args are permitted", k)
		}
	}
}

// TestMCPConfigPreservesTopLevelKeys verifies WriteConfig does not drop
// top-level keys that are not mcpServers (globalShortcut, theme, etc.).
func TestMCPConfigPreservesTopLevelKeys(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "claude_desktop_config.json")

	// Seed config with an extra top-level key, a theme key, and a pre-existing mcpServer.
	seed := map[string]any{
		"globalShortcut": "Ctrl+Space",
		"theme":          "dark",
		"mcpServers": map[string]any{
			"existing-server": map[string]any{
				"command": "python",
				"args":    []string{"server.py"},
			},
		},
	}
	data, _ := json.MarshalIndent(seed, "", "  ")
	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatal(err)
	}

	if err := WriteConfig(configPath); err != nil {
		t.Fatalf("WriteConfig failed: %v", err)
	}

	result, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(result, &top); err != nil {
		t.Fatalf("result not valid JSON: %v", err)
	}

	// All three original keys must still be present.
	for _, k := range []string{"globalShortcut", "theme", "mcpServers"} {
		if _, ok := top[k]; !ok {
			t.Errorf("top-level key %q was dropped by WriteConfig", k)
		}
	}

	// globalShortcut and theme must have their original values.
	var shortcut string
	if err := json.Unmarshal(top["globalShortcut"], &shortcut); err != nil || shortcut != "Ctrl+Space" {
		t.Errorf("globalShortcut value changed: %s", top["globalShortcut"])
	}
	var theme string
	if err := json.Unmarshal(top["theme"], &theme); err != nil || theme != "dark" {
		t.Errorf("theme value changed: %s", top["theme"])
	}

	// Existing mcpServer entry must still be present.
	var mcpServers map[string]json.RawMessage
	if err := json.Unmarshal(top["mcpServers"], &mcpServers); err != nil {
		t.Fatalf("mcpServers not parseable: %v", err)
	}
	if _, ok := mcpServers["existing-server"]; !ok {
		t.Error("pre-existing mcpServers.existing-server was clobbered")
	}
	// Relayer entry must have been added.
	if _, ok := mcpServers[MCPServerKey]; !ok {
		t.Errorf("mcpServers.%q not written", MCPServerKey)
	}
}

// helpers

func keys(m map[string]json.RawMessage) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	return ks
}
