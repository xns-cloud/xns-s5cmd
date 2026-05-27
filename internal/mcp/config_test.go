package mcp

import (
	"encoding/json"
	"os"
	"os/exec"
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
	if len(entry.Args) != 1 || entry.Args[0] != "@xns/relayer-mcp@latest" {
		t.Errorf("unexpected args: %v", entry.Args)
	}
}

// TestMergeNoClobber: WriteConfig preserves pre-existing mcpServers keys.
func TestMergeNoClobber(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "mcp.json")

	// Seed with an existing server entry.
	existing := map[string]interface{}{
		"mcpServers": map[string]interface{}{
			"other-server": map[string]interface{}{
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
		t.Error("env block must not be written into Claude config (Builder Warning B2)")
	}
}

// TestNodePreflightAbsent: CheckNodeVersion returns error when node is not in PATH.
func TestNodePreflightAbsent(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		// node truly not installed — verify the error message.
		err := CheckNodeVersion()
		if err == nil {
			t.Fatal("expected error when node absent")
		}
		if !strings.Contains(err.Error(), "Node.js 20+") {
			t.Errorf("expected Node.js 20+ in message, got: %v", err)
		}
		return
	}
	t.Skip("node is installed — cannot test absent case without PATH manipulation")
}

// TestNodePreflightOldVersion: CheckNodeVersion with a stubbed old node.
func TestNodePreflightOldVersion(t *testing.T) {
	// Create a stub node that returns "v18.20.0".
	dir := t.TempDir()
	stub := filepath.Join(dir, "node")
	if runtime.GOOS == "windows" {
		stub = filepath.Join(dir, "node.bat")
		os.WriteFile(stub, []byte("@echo v18.20.0\n"), 0755)
	} else {
		os.WriteFile(stub, []byte("#!/bin/sh\necho v18.20.0\n"), 0755)
	}

	// Prepend stub dir to PATH.
	origPath := os.Getenv("PATH")
	os.Setenv("PATH", dir+string(os.PathListSeparator)+origPath)
	t.Cleanup(func() { os.Setenv("PATH", origPath) })

	err := CheckNodeVersion()
	if err == nil {
		t.Fatal("expected error for node v18")
	}
	if !strings.Contains(err.Error(), "Node.js 20+") {
		t.Errorf("expected Node.js 20+ in error, got: %v", err)
	}
}

// TestNodePreflightV20: CheckNodeVersion with a stub node v20 returns nil.
func TestNodePreflightV20(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "node")
	if runtime.GOOS == "windows" {
		stub = filepath.Join(dir, "node.bat")
		os.WriteFile(stub, []byte("@echo v20.11.0\n"), 0755)
	} else {
		os.WriteFile(stub, []byte("#!/bin/sh\necho v20.11.0\n"), 0755)
	}

	origPath := os.Getenv("PATH")
	os.Setenv("PATH", dir+string(os.PathListSeparator)+origPath)
	t.Cleanup(func() { os.Setenv("PATH", origPath) })

	if err := CheckNodeVersion(); err != nil {
		t.Errorf("expected nil for node v20, got: %v", err)
	}
}

// TestPrintConfig: EntryJSON returns valid JSON with the expected shape.
func TestPrintConfig(t *testing.T) {
	block, err := EntryJSON()
	if err != nil {
		t.Fatalf("EntryJSON failed: %v", err)
	}

	var result map[string]interface{}
	if err := json.Unmarshal([]byte(block), &result); err != nil {
		t.Fatalf("EntryJSON output is not valid JSON: %v", err)
	}

	servers, ok := result["mcpServers"].(map[string]interface{})
	if !ok {
		t.Fatal("missing mcpServers in EntryJSON output")
	}
	if _, ok := servers[MCPServerKey]; !ok {
		t.Errorf("missing %q in EntryJSON mcpServers", MCPServerKey)
	}
}

// TestMCPEntryExactKeys verifies the written entry contains exactly the keys
// "command" and "args" — no env block, no stray keys (AC-9, Builder Warning B2).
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

// TestMCPConfigPreservesTopLevelKeys verifies MF-4: WriteConfig must not drop
// top-level keys that are not mcpServers (globalShortcut, theme, etc.).
func TestMCPConfigPreservesTopLevelKeys(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "claude_desktop_config.json")

	// Seed config with an extra top-level key, a theme key, and a pre-existing mcpServer.
	seed := map[string]interface{}{
		"globalShortcut": "Ctrl+Space",
		"theme":          "dark",
		"mcpServers": map[string]interface{}{
			"existing-server": map[string]interface{}{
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
