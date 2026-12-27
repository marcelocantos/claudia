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
