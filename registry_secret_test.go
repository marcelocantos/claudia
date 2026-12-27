// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package claudia

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The registry file is the grant store. A Playwright extension token in a
// seat's MCP env must not be written there, and the file must not be
// world-readable. The seat keeps browser access by naming the wrapper,
// which reads the keychain itself.
func TestRegistrySaveIsPrivateAndDropsExtensionToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grants.json")
	if err := os.WriteFile(path, []byte("[]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := NewRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	const token = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" // 43
	const other = "keep-me"
	err = r.Register(AgentDef{
		Name: "jv-probe", SessionID: "session-probe",
		MCPServers: []MCPServer{
			{
				Name: "playwright", Type: "stdio", Command: "sh",
				Args: []string{
					"-c", `cd "$1" && shift && exec "$@"`, "sh", "/tmp/scratch",
					"npx", "@playwright/mcp@latest", "--extension", "--isolated",
					"--user-agent", "JevonsFleetBrowser/1 (Playwright MCP; not the owner)",
				},
				Env: map[string]string{
					"PLAYWRIGHT_MCP_EXTENSION_TOKEN": token,
					"OTHER":                          other,
				},
			},
			{
				Name: "playwright-firefox", Type: "stdio", Command: "npx",
				Args: []string{"@playwright/mcp@latest", "--browser", "firefox", "--isolated"},
				Env:  map[string]string{"PLAYWRIGHT_MCP_EXTENSION_TOKEN": token},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	registered := r.Def("jv-probe")
	if registered == nil || len(registered.MCPServers) != 2 {
		t.Fatal("Register lost the seat or its servers")
	}
	for _, s := range registered.MCPServers {
		if _, ok := s.Env[PlaywrightExtensionTokenEnv]; ok {
			t.Fatal("Register retained a token in memory")
		}
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("grants mode = %o, want 0600", st.Mode().Perm())
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if strings.Contains(text, token) || strings.Contains(text, "PLAYWRIGHT_MCP_EXTENSION_TOKEN") {
		t.Fatal("grants.json stored the Playwright extension token")
	}
	if !strings.Contains(text, "playwright-mcp-extension") {
		t.Fatal("extension seat was not rewritten to the wrapper command")
	}
	if !strings.Contains(text, other) {
		t.Fatal("unrelated env entry was dropped")
	}
	if !strings.Contains(text, "firefox") {
		t.Fatal("non-extension playwright command was rewritten")
	}
	reloaded, err := NewRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	got := reloaded.Def("jv-probe")
	if got == nil || len(got.MCPServers) != 2 {
		t.Fatalf("reloaded def = %+v", got)
	}
	ext, fx := got.MCPServers[0], got.MCPServers[1]
	if _, ok := ext.Env["PLAYWRIGHT_MCP_EXTENSION_TOKEN"]; ok {
		t.Fatal("reloaded extension server still has the token")
	}
	if ext.Env["OTHER"] != other {
		t.Fatalf("reloaded OTHER = %q", ext.Env["OTHER"])
	}
	if !strings.HasSuffix(ext.Args[4], "playwright-mcp-extension") {
		t.Fatalf("reloaded command = %q args = %q", ext.Command, ext.Args)
	}
	for _, a := range ext.Args {
		if a == "--extension" || strings.Contains(a, "@playwright/mcp") {
			t.Fatalf("wrapper args still launch npx directly: %q", ext.Args)
		}
	}
	if _, ok := fx.Env["PLAYWRIGHT_MCP_EXTENSION_TOKEN"]; ok {
		t.Fatal("reloaded firefox server still has the token")
	}
	if fx.Command != "npx" {
		t.Fatalf("firefox command = %q, want npx", fx.Command)
	}
}

// Opening a legacy grant must be enough: the broker may launch a seat
// before anything calls Register, and might never save the file again.
func TestNewRegistryMigratesExtensionGrantOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grants.json")
	const legacy = `[{"name":"old","session_id":"session","mcp_servers":[
		{"name":"playwright","type":"stdio","command":"npx",
		 "args":["@playwright/mcp@latest","--extension","--isolated"],
		 "env":{"PLAYWRIGHT_MCP_EXTENSION_TOKEN":"synthetic-secret","OTHER":"keep"}}
	]}]`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := NewRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	def := r.Def("old")
	if def == nil || len(def.MCPServers) != 1 {
		t.Fatal("lost the legacy seat")
	}
	s := def.MCPServers[0]
	if _, ok := s.Env[PlaywrightExtensionTokenEnv]; ok || s.Command != PlaywrightExtensionWrapper() || s.Env["OTHER"] != "keep" {
		t.Error("in-memory server was not migrated")
	}
	arg, cleanup, err := prepareClaudeMCPConfig(registryConfig(def, false))
	if err != nil {
		t.Fatal(err)
	}
	if cleanup != nil {
		defer cleanup()
	}
	if strings.Contains(arg, "synthetic-secret") || !strings.Contains(arg, "playwright-mcp-extension") {
		t.Error("Claude MCP config did not use the token-free launcher")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("grants mode = %o, want 0600", info.Mode().Perm())
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if strings.Contains(text, "synthetic-secret") || strings.Contains(text, PlaywrightExtensionTokenEnv) ||
		!strings.Contains(text, "playwright-mcp-extension") || !strings.Contains(text, "--isolated") {
		t.Error("stored server was not migrated")
	}
	if _, err := NewRegistry(path); err != nil {
		t.Fatal(err)
	}
	again, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(info, again) {
		t.Error("reopening a clean grant replaced the file")
	}
}

func TestNewRegistryRepairsModeWithoutRewritingCleanGrants(t *testing.T) {
	path := filepath.Join(t.TempDir(), "grants.json")
	const clean = "[ ]\n"
	if err := os.WriteFile(path, []byte(clean), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewRegistry(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 || string(body) != clean {
		t.Error("mode-only repair must make grants private without rewriting them")
	}
}
