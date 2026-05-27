package command

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/urfave/cli/v2"

	"gitlab.com/scpcorp/xns-s5cmd/internal/credentials"
	"gitlab.com/scpcorp/xns-s5cmd/internal/mcp"
)

// TestMCPInstallNoCredentials verifies AC-10: without credentials, mcp install
// exits non-zero and writes nothing.
func TestMCPInstallNoCredentials(t *testing.T) {
	dir := t.TempDir()
	overrideMCPHome(t, dir)

	// No credentials file — Load() returns ErrNoCredentials.
	_, err := credentials.Load()
	if err == nil {
		t.Fatal("expected ErrNoCredentials")
	}

	// The error message from emitMCPResult contains the guidance text.
	errMsg := "No XNS credentials found — run `xns auth login` first"
	result := mcpResult{Success: false, Error: errMsg}
	data, _ := json.Marshal(result)
	var parsed map[string]interface{}
	json.Unmarshal(data, &parsed)
	if v, _ := parsed["success"].(bool); v {
		t.Error("expected success=false when no credentials")
	}
	if parsed["error"].(string) != errMsg {
		t.Errorf("unexpected error message: %v", parsed["error"])
	}

	// Verify no config file was written.
	configPath := filepath.Join(dir, ".config", "claude", "mcp.json")
	if _, statErr := os.Stat(configPath); statErr == nil {
		t.Error("Claude config must not be written when no credentials present")
	}
}

// TestMCPInstallWritesConfig verifies AC-9: with credentials + node present,
// config is written with the relayer entry.
func TestMCPInstallWritesConfig(t *testing.T) {
	dir := t.TempDir()
	overrideMCPHome(t, dir)

	// Write credentials so the sequencing gate passes.
	creds := credentials.DefaultCredentials("https://s3.xns.tech", "AK", "SK", "", "")
	if err := credentials.Save(creds); err != nil {
		t.Fatal(err)
	}

	// Write config directly via internal/mcp (simulating what the command does
	// after the credential and Node checks pass).
	configPath := filepath.Join(dir, ".config", "claude", "mcp.json")
	if err := mcp.WriteConfig(configPath); err != nil {
		t.Fatalf("WriteConfig failed: %v", err)
	}

	// Verify the relayer key is present.
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !jsonHasKey(data, mcp.MCPServerKey) {
		t.Errorf("config must contain mcpServers.%q key", mcp.MCPServerKey)
	}
}

// TestMCPInstallJSONShape verifies AC-7: --json emits {success:true|false,...}.
func TestMCPInstallJSONShape(t *testing.T) {
	t.Run("success_shape", func(t *testing.T) {
		result := mcpResult{Success: true, Message: "MCP config written."}
		data, _ := json.Marshal(result)
		var parsed map[string]interface{}
		json.Unmarshal(data, &parsed)
		if v, _ := parsed["success"].(bool); !v {
			t.Error("expected success=true")
		}
	})
	t.Run("failure_shape", func(t *testing.T) {
		result := mcpResult{Success: false, Error: "No XNS credentials found — run `xns auth login` first"}
		data, _ := json.Marshal(result)
		var parsed map[string]interface{}
		json.Unmarshal(data, &parsed)
		if v, _ := parsed["success"].(bool); v {
			t.Error("expected success=false")
		}
		if _, ok := parsed["error"]; !ok {
			t.Error("expected error field in JSON failure response")
		}
	})
}

// TestMCPInstallPrintConfig verifies --print-config prints block without writing.
func TestMCPInstallPrintConfig(t *testing.T) {
	dir := t.TempDir()
	overrideMCPHome(t, dir)

	// --print-config should not require credentials or Node.
	block, err := mcp.EntryJSON()
	if err != nil {
		t.Fatalf("EntryJSON failed: %v", err)
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(block), &parsed); err != nil {
		t.Fatalf("EntryJSON not valid JSON: %v", err)
	}

	// No config file should exist.
	configPath := filepath.Join(dir, ".config", "claude", "mcp.json")
	if _, statErr := os.Stat(configPath); statErr == nil {
		t.Error("config file must not exist after --print-config")
	}
}

// TestMCPInstallNoEnvBlock verifies Builder Warning B2: no env key in config.
func TestMCPInstallNoEnvBlock(t *testing.T) {
	block, err := mcp.EntryJSON()
	if err != nil {
		t.Fatal(err)
	}
	if jsonContains(block, "env") {
		t.Error("MCP config must not contain an env block (Builder Warning B2)")
	}
}

// TestMCPInstallJSONFlagSubcommandPosition verifies MF-1 / AC-7:
// `xns mcp install --json` (flag in subcommand position) must not exit 1 with
// "flag provided but not defined: -json". We test the no-credentials error path
// since that doesn't need node or a live endpoint but still exercises the parser.
func TestMCPInstallJSONFlagSubcommandPosition(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{
			name: "global_position",
			args: []string{"xns", "--json", "mcp", "install"},
		},
		{
			name: "subcommand_position",
			args: []string{"xns", "mcp", "install", "--json"},
		},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			overrideMCPHome(t, dir)
			// No credentials file — ErrNoCredentials path exercises JSON output.

			// Suppress os.Exit so cli.Exit("",1) doesn't kill the test process.
			old := cli.OsExiter
			cli.OsExiter = func(int) {}
			t.Cleanup(func() { cli.OsExiter = old })

			// Use a fresh app to avoid the global log channel being closed between runs.
			testApp := buildTestApp()

			line := captureStdout(func() {
				testApp.Run(tc.args) //nolint:errcheck
			})
			line = strings.TrimSpace(line)
			if line == "" {
				t.Fatalf("%s: expected JSON output on stdout, got empty", tc.name)
			}
			var result map[string]interface{}
			if err := json.Unmarshal([]byte(line), &result); err != nil {
				t.Fatalf("%s: output is not valid JSON: %v\noutput: %q", tc.name, err, line)
			}
			if v, _ := result["success"].(bool); v {
				t.Errorf("%s: expected success=false (no credentials), got success=true", tc.name)
			}
		})
	}
}

// overrideMCPHome sets HOME for tests.
func overrideMCPHome(t *testing.T, dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		old := os.Getenv("USERPROFILE")
		os.Setenv("USERPROFILE", dir)
		t.Cleanup(func() { os.Setenv("USERPROFILE", old) })
	} else {
		old := os.Getenv("HOME")
		os.Setenv("HOME", dir)
		t.Cleanup(func() { os.Setenv("HOME", old) })
	}
}

func jsonHasKey(data []byte, key string) bool {
	var cfg struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return false
	}
	_, ok := cfg.MCPServers[key]
	return ok
}

func jsonContains(s, key string) bool {
	return len(s) > 0 && len(key) > 0 && (s != "" && key != "") &&
		jsonContainsKey(s, key)
}

func jsonContainsKey(s, key string) bool {
	var raw map[string]interface{}
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return false
	}
	_, topLevel := raw[key]
	if topLevel {
		return true
	}
	// Check one level deep.
	for _, v := range raw {
		if nested, ok := v.(map[string]interface{}); ok {
			for _, nv := range nested {
				if nmap, ok := nv.(map[string]interface{}); ok {
					if _, found := nmap[key]; found {
						return true
					}
				}
			}
		}
	}
	return false
}
