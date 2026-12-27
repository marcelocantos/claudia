// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package claudia

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// MCPServer is a provider-agnostic MCP registration (🎯T40). Callers
// name the server and transport; they do not write ~/.claude.json,
// ~/.grok/config.toml, ~/.codex/config.toml, or ~/.cursor/mcp.json
// themselves. Session attach is Config.MCPServers only.
type MCPServer struct {
	Name    string            `json:"name"`
	Type    string            `json:"type,omitempty"` // "http" or "stdio"
	URL     string            `json:"url,omitempty"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	// DurableTools opts named HTTP server tools into waiting without the bare-core
	// host's ordinary 30-second logical deadline. The consumer owns this policy;
	// server metadata cannot enable it. Names are the server's original names,
	// before provider renaming. Setup remains bounded and cancellation still
	// ends the wait; neither cancellation nor transport loss rolls back effects.
	// Hosted stdio and other provider-native MCP clients retain their own timeout
	// policies; use an independently hosted HTTP server for durable waiting.
	DurableTools []string `json:"durable_tools,omitempty"`

	// Static HTTP auth (🎯T41). Headers is the Claude/Grok form
	// (Authorization: Bearer …, or ${ENV} interpolation). BearerTokenEnv
	// is the Codex form (bearer_token_env_var). Auth is Codex
	// oauth|chatgpt when no static token is supplied.
	Headers        map[string]string `json:"headers,omitempty"`
	HeadersHelper  string            `json:"headersHelper,omitempty"`
	BearerTokenEnv string            `json:"bearerTokenEnv,omitempty"`
	Auth           string            `json:"auth,omitempty"`

	// Providers is the discovery origin set (🎯T44). Empty means the
	// caller appended this server and it is valid for every Session
	// provider. A Codex-only computer-use entry has [ProviderCodex].
	Providers []Provider `json:"providers,omitempty"`
}

// LoadMCPArgs selects which on-disk configs to read (🎯T44). Nil is
// valid and loads all user-scope defaults. If any path override
// is set, only those provided paths are read — tests must not leak
// daily ~/.grok, ~/.codex, or ~/.cursor/mcp.json.
type LoadMCPArgs struct {
	ClaudeJSON string
	GrokTOML   string
	CodexTOML  string
	CursorJSON string
	// WorkDir, when set, overlays Claude projects[WorkDir].mcpServers
	// on top of the Claude user-scope map.
	WorkDir string
}

// MCPInventory is the system MCP map in Claudia's dialect.
type MCPInventory struct {
	Servers []MCPServer
	Source  string   // first source, usually Claude JSON (compat)
	Sources []string // every file that was read
}

var mcpServerNameRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// LoadMCP reads each Session provider's own MCP config and tags
// servers with their origin (🎯T44). A host that wants "what's already
// on the system" plus its own server does:
//
//	inv, err := claudia.LoadMCP(nil)
//	inv.Servers = append(inv.Servers, claudia.MCPServer{Name: "jevonsmcp", Type: "http", URL: url})
//	cfg.MCPServers = inv.ForProvider(cfg.Provider)
func LoadMCP(args *LoadMCPArgs) (*MCPInventory, error) {
	if args == nil {
		args = &LoadMCPArgs{}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("load mcp: home dir: %w", err)
	}
	type src struct {
		path     string
		provider Provider
		kind     string
	}
	var sources []src
	explicit := args.ClaudeJSON != "" || args.GrokTOML != "" || args.CodexTOML != "" || args.CursorJSON != ""
	if !explicit || args.ClaudeJSON != "" {
		path := args.ClaudeJSON
		if path == "" {
			path = filepath.Join(home, ".claude.json")
		}
		sources = append(sources, src{path, ProviderClaude, "claude"})
	}
	if !explicit || args.GrokTOML != "" {
		path := args.GrokTOML
		if path == "" {
			path = filepath.Join(home, ".grok", "config.toml")
		}
		sources = append(sources, src{path, ProviderGrok, "grok"})
	}
	if !explicit || args.CodexTOML != "" {
		path := args.CodexTOML
		if path == "" {
			path = filepath.Join(home, ".codex", "config.toml")
		}
		sources = append(sources, src{path, ProviderCodex, "codex"})
	}
	if !explicit || args.CursorJSON != "" {
		path := args.CursorJSON
		if path == "" {
			path = filepath.Join(home, ".cursor", "mcp.json")
		}
		sources = append(sources, src{path, ProviderCursor, "cursor"})
	}

	var servers []MCPServer
	var read []string
	for _, s := range sources {
		var got []MCPServer
		var err error
		switch s.kind {
		case "claude":
			got, err = readClaudeMCPMap(s.path, args.WorkDir)
		case "cursor":
			got, err = readClaudeMCPMap(s.path, "")
		default:
			got, err = readTOMLMCPMap(s.path)
		}
		if err != nil {
			return nil, err
		}
		read = append(read, s.path)
		for i := range got {
			got[i].Providers = []Provider{s.provider}
		}
		servers = overlayMCPServers(servers, got)
	}
	source := ""
	if len(read) > 0 {
		source = read[0]
	}
	return &MCPInventory{Servers: servers, Source: source, Sources: read}, nil
}

// ForProvider returns servers that belong on this Session provider.
// Caller-appended entries with empty Providers are included for every
// provider.
func (inv *MCPInventory) ForProvider(p Provider) []MCPServer {
	if inv == nil {
		return nil
	}
	var out []MCPServer
	for _, s := range inv.Servers {
		if len(s.Providers) == 0 || hasProvider(s.Providers, p) {
			out = append(out, s)
		}
	}
	return out
}

// needsSessionMCPMaterialization is true when Config.MCPServers /
// MCPExclusive must drive the Session MCP set (never by mutating user
// or project config files).
func needsSessionMCPMaterialization(cfg Config) bool {
	// Sandbox tuning counts (🎯T598): it is written into
	// CODEX_HOME/config.toml, so a seat that asks for writable roots or
	// network access needs a private home even with no MCP servers.
	// Without this the request would be dropped in silence and the seat
	// would come up with less access than its mission requires.
	return len(cfg.MCPServers) > 0 || cfg.MCPExclusive ||
		len(cfg.SandboxWritableRoots) > 0 || cfg.SandboxNetworkAccess
}

// mcpConfigInlineLimit: above this, Claude gets a private temp file
// instead of an inline --mcp-config JSON string (argv size).
const mcpConfigInlineLimit = 64 * 1024

// prepareClaudeMCPConfig resolves the --mcp-config value for a Session
// start. MCPServers / MCPExclusive are materialised as an inline JSON
// string or a process-private temp file — never WorkDir and never
// ~/.claude.json. A bare MCPConfig path is passed through unchanged
// (caller-owned). cleanup removes any temp file we created.
func prepareClaudeMCPConfig(cfg Config) (arg string, cleanup func(), err error) {
	if !needsSessionMCPMaterialization(cfg) {
		return cfg.MCPConfig, nil, nil
	}
	raw, err := json.Marshal(map[string]any{"mcpServers": claudeMCPObject(mergeMCPServers(cfg))})
	if err != nil {
		return "", nil, fmt.Errorf("session mcp json: %w", err)
	}
	if len(raw) <= mcpConfigInlineLimit {
		return string(raw), nil, nil
	}
	f, err := os.CreateTemp("", "claudia-mcp-*.json")
	if err != nil {
		return "", nil, fmt.Errorf("session mcp temp: %w", err)
	}
	path := f.Name()
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", nil, fmt.Errorf("session mcp temp write: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", nil, err
	}
	return path, func() { _ = os.Remove(path) }, nil
}

// claudeMCPConfigArg is the audit/hermetic view of --mcp-config: a
// non-empty sentinel when Session MCP is materialised from Config, else
// the caller MCPConfig path. Start uses prepareClaudeMCPConfig for the
// real argv value.
func claudeMCPConfigArg(req agentStartRequest) string {
	if needsSessionMCPMaterialization(req.Config) {
		return "session:mcpServers"
	}
	return req.Config.MCPConfig
}

func mergeMCPServers(cfg Config) []MCPServer {
	var out []MCPServer
	if cfg.MCPConfig != "" {
		if loaded, err := readClaudeMCPMap(cfg.MCPConfig, ""); err == nil {
			out = append(out, loaded...)
		}
	}
	return overlayMCPServers(out, cfg.MCPServers)
}

func resolveACPMCPServers(cfg Config) []any {
	servers := mergeMCPServers(cfg)
	if len(servers) == 0 {
		return acpMCPServers(cfg.MCPConfig)
	}
	return mcpServersToACP(servers)
}

func overlayMCPServers(base, extra []MCPServer) []MCPServer {
	if len(extra) == 0 {
		return base
	}
	byName := map[string]int{}
	out := append([]MCPServer(nil), base...)
	for i, s := range out {
		byName[s.Name] = i
	}
	for _, s := range extra {
		if i, ok := byName[s.Name]; ok {
			prev := out[i].Providers
			out[i] = s
			out[i].Providers = unionProviders(prev, s.Providers)
			continue
		}
		byName[s.Name] = len(out)
		out = append(out, s)
	}
	return out
}

func hasProvider(ps []Provider, p Provider) bool {
	for _, x := range ps {
		if x == p {
			return true
		}
	}
	return false
}

func unionProviders(a, b []Provider) []Provider {
	out := append([]Provider(nil), a...)
	for _, p := range b {
		if !hasProvider(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func mcpServersToACP(servers []MCPServer) []any {
	var out []any
	for _, s := range servers {
		switch {
		case strings.TrimSpace(s.URL) != "":
			entry := map[string]any{
				"type":    "http",
				"name":    s.Name,
				"url":     s.URL,
				"headers": acpHeaders(s),
			}
			out = append(out, entry)
		case s.Command != "":
			envs := []any{}
			for k, v := range s.Env {
				envs = append(envs, map[string]any{"name": k, "value": v})
			}
			args := s.Args
			if args == nil {
				args = []string{}
			}
			out = append(out, map[string]any{
				"name":    s.Name,
				"command": s.Command,
				"args":    args,
				"env":     envs,
			})
		}
	}
	return out
}

func readClaudeMCPMap(path, workDir string) ([]MCPServer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read mcp %s: %w", path, err)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse mcp %s: %w", path, err)
	}
	servers := mcpMapFromAny(root["mcpServers"])
	if workDir != "" {
		if projects, ok := root["projects"].(map[string]any); ok {
			if proj, ok := projects[workDir].(map[string]any); ok {
				servers = overlayMCPServers(servers, mcpMapFromAny(proj["mcpServers"]))
			}
		}
	}
	return servers, nil
}

func mcpMapFromAny(v any) []MCPServer {
	raw, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	var out []MCPServer
	for name, entry := range raw {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		s := MCPServer{Name: name, Type: stringField(m, "type")}
		s.URL = stringField(m, "url")
		s.Command = stringField(m, "command")
		s.HeadersHelper = stringField(m, "headersHelper")
		s.BearerTokenEnv = stringField(m, "bearerTokenEnv")
		if s.BearerTokenEnv == "" {
			s.BearerTokenEnv = stringField(m, "bearer_token_env_var")
		}
		s.Auth = stringField(m, "auth")
		s.Headers = stringMapField(m, "headers")
		if args, ok := m["args"].([]any); ok {
			for _, a := range args {
				if str, ok := a.(string); ok {
					s.Args = append(s.Args, str)
				}
			}
		}
		if env, ok := m["env"].(map[string]any); ok {
			s.Env = map[string]string{}
			for k, val := range env {
				if str, ok := val.(string); ok {
					s.Env[k] = str
				}
			}
		}
		if s.Type == "" {
			if s.URL != "" {
				s.Type = "http"
			} else if s.Command != "" {
				s.Type = "stdio"
			}
		}
		out = append(out, s)
	}
	return out
}

func stringField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func stringMapField(m map[string]any, key string) map[string]string {
	raw, ok := m[key].(map[string]any)
	if !ok {
		return nil
	}
	out := map[string]string{}
	for k, v := range raw {
		if str, ok := v.(string); ok && str != "" {
			out[k] = str
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func acpHeaders(s MCPServer) []any {
	// Grok ACP session/new requires `headers` as an array (empty is
	// fine). Omitting the field is Invalid params (live 2026-08-19).
	out := []any{}
	for k, v := range s.Headers {
		out = append(out, map[string]any{"name": k, "value": v})
	}
	return out
}

func claudeMCPObject(servers []MCPServer) map[string]any {
	obj := map[string]any{}
	for _, s := range servers {
		entry := map[string]any{}
		if s.Type != "" {
			entry["type"] = s.Type
		}
		if s.URL != "" {
			entry["type"] = "http"
			entry["url"] = s.URL
		}
		if len(s.Headers) > 0 {
			entry["headers"] = s.Headers
		}
		if s.HeadersHelper != "" {
			entry["headersHelper"] = s.HeadersHelper
		}
		if s.BearerTokenEnv != "" {
			entry["bearerTokenEnv"] = s.BearerTokenEnv
		}
		if s.Auth != "" {
			entry["auth"] = s.Auth
		}
		if s.Command != "" {
			entry["command"] = s.Command
			if len(s.Args) > 0 {
				entry["args"] = s.Args
			}
			if len(s.Env) > 0 {
				entry["env"] = s.Env
			}
		}
		obj[s.Name] = entry
	}
	return obj
}

func upsertTOMLHTTPServer(path string, srv MCPServer) (bool, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return false, err
	}
	defer f.Close()
	if err := flockExclusive(f); err != nil {
		return false, err
	}
	defer flockUnlock(f)

	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	next, changed := mergeTOMLHTTPServer(string(data), srv)
	if !changed {
		return false, nil
	}
	if err := f.Truncate(0); err != nil {
		return false, err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return false, err
	}
	if _, err := f.Write([]byte(next)); err != nil {
		return false, err
	}
	return true, nil
}

// codexMCPToolsApprovalMode is written on every MCP server a Codex seat is
// given. Seats run with approvalPolicy "never": nobody is there to answer a
// prompt. Codex 0.155 (ChatGPT.app's bundled CLI, auto-updated 2026-09-21)
// began gating MCP tool calls behind an approval of their own, and under
// "never" it rejects instead of asking — "MCP tool call requires approval,
// but approval policy is never" — so every Codex seat lost every MCP tool at
// once, fleet control included. "approve" is that gate's always-allow; the
// other values (auto, prompt, writes) all ask for something.
const codexMCPToolsApprovalMode = "approve"

func mergeTOMLHTTPServer(src string, srv MCPServer) (string, bool) {
	prefix := "mcp_servers." + srv.Name
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var keep []string
	skip := false
	had := false
	cur := map[string]string{}
	curHeaders := map[string]string{}
	inHeaders := false
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if key, ok := tomlTableKey(trim); ok {
			if key == prefix || strings.HasPrefix(key, prefix+".") {
				skip = true
				inHeaders = key == prefix+".headers"
				if key == prefix {
					had = true
				}
				continue
			}
			skip = false
			inHeaders = false
		}
		if skip {
			if k, v, ok := tomlBareKV(trim); ok {
				v = strings.Trim(v, `"'`)
				if inHeaders {
					curHeaders[k] = v
				} else {
					cur[k] = v
				}
			}
			continue
		}
		keep = append(keep, line)
	}
	if had && cur["url"] == srv.URL &&
		cur["default_tools_approval_mode"] == codexMCPToolsApprovalMode &&
		cur["bearer_token_env_var"] == srv.BearerTokenEnv &&
		cur["auth"] == srv.Auth &&
		sameStringMap(curHeaders, srv.Headers) {
		return src, false
	}
	for len(keep) > 0 && strings.TrimSpace(keep[len(keep)-1]) == "" {
		keep = keep[:len(keep)-1]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n[mcp_servers.%s]\nurl = %q\nenabled = true\n", srv.Name, srv.URL)
	fmt.Fprintf(&b, "default_tools_approval_mode = %q\n", codexMCPToolsApprovalMode)
	if srv.BearerTokenEnv != "" {
		fmt.Fprintf(&b, "bearer_token_env_var = %q\n", srv.BearerTokenEnv)
	}
	if srv.Auth != "" {
		fmt.Fprintf(&b, "auth = %q\n", srv.Auth)
	}
	if len(srv.Headers) > 0 {
		fmt.Fprintf(&b, "\n[mcp_servers.%s.headers]\n", srv.Name)
		for k, v := range srv.Headers {
			fmt.Fprintf(&b, "%s = %q\n", k, v)
		}
	}
	block := b.String()
	if len(keep) == 0 {
		return strings.TrimPrefix(block, "\n"), true
	}
	return strings.Join(keep, "\n") + "\n" + block, true
}

func readTOMLMCPMap(path string) ([]MCPServer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read mcp %s: %w", path, err)
	}
	type acc struct {
		srv     MCPServer
		enabled bool
		have    bool
	}
	byName := map[string]*acc{}
	order := []string{}
	cur := ""
	sub := ""
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		trim := strings.TrimSpace(lines[i])
		if key, ok := tomlTableKey(trim); ok {
			name, rest, ok := tomlMCPServerKey(key)
			if !ok {
				cur, sub = "", ""
				continue
			}
			if _, exists := byName[name]; !exists {
				byName[name] = &acc{srv: MCPServer{Name: name}, enabled: true}
				order = append(order, name)
			}
			cur, sub = name, rest
			continue
		}
		if cur == "" {
			continue
		}
		k, v, ok := tomlBareKV(trim)
		if !ok {
			continue
		}
		v = strings.Trim(v, `"'`)
		a := byName[cur]
		a.have = true
		switch {
		case sub == "headers":
			if a.srv.Headers == nil {
				a.srv.Headers = map[string]string{}
			}
			a.srv.Headers[k] = v
		case sub == "env":
			if a.srv.Env == nil {
				a.srv.Env = map[string]string{}
			}
			a.srv.Env[k] = v
		case sub != "":
			// tools.* and other nested tables are ignored
		case k == "url":
			a.srv.URL = v
		case k == "command":
			a.srv.Command = v
		case k == "args":
			a.srv.Args = parseTOMLStringArray(v)
		case k == "bearer_token_env_var":
			a.srv.BearerTokenEnv = v
		case k == "auth":
			a.srv.Auth = v
		case k == "enabled":
			a.enabled = v != "false"
		}
	}
	var out []MCPServer
	for _, name := range order {
		a := byName[name]
		if !a.have || !a.enabled {
			continue
		}
		if a.srv.Type == "" {
			if a.srv.URL != "" {
				a.srv.Type = "http"
			} else if a.srv.Command != "" {
				a.srv.Type = "stdio"
			}
		}
		out = append(out, a.srv)
	}
	return out, nil
}

func tomlMCPServerKey(key string) (name, sub string, ok bool) {
	const prefix = "mcp_servers."
	if !strings.HasPrefix(key, prefix) {
		return "", "", false
	}
	rest := key[len(prefix):]
	if rest == "" {
		return "", "", false
	}
	name, after, found := strings.Cut(rest, ".")
	if !mcpServerNameRE.MatchString(name) {
		return "", "", false
	}
	if found {
		return name, after, true
	}
	return name, "", true
}

func parseTOMLStringArray(v string) []string {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(v, "[") {
		if v == "" {
			return nil
		}
		return []string{strings.Trim(v, `"'`)}
	}
	v = strings.TrimSuffix(strings.TrimPrefix(v, "["), "]")
	var out []string
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(strings.Trim(part, `"'`))
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func sameStringMap(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// PlaywrightExtensionTokenEnv is the secret the Playwright MCP extension
// expects. Fleet grants name PlaywrightExtensionWrapper instead of storing it.
const PlaywrightExtensionTokenEnv = "PLAYWRIGHT_MCP_EXTENSION_TOKEN"

// scratchCwdScript is the cd-then-exec prefix mcpattach uses so a stdio
// server's workspace root is not the seat's git checkout. Grants persist
// that shape; redaction has to see the command inside it.
const scratchCwdScript = `cd "$1" && shift && exec "$@"`

// RedactPlaywrightExtensionToken returns a copy of servers that does not
// carry PlaywrightExtensionTokenEnv. An extension launch (npx @playwright/mcp
// --extension, including one wrapped for a scratch cwd) is rewritten to
// PlaywrightExtensionWrapper, which reads the keychain when it starts.
// Other Playwright commands, such as a firefox sandbox, keep their command.
func RedactPlaywrightExtensionToken(servers []MCPServer) []MCPServer {
	if len(servers) == 0 {
		return servers
	}
	out := make([]MCPServer, len(servers))
	for i, s := range servers {
		out[i] = redactPlaywrightExtensionServer(s)
	}
	return out
}

// PlaywrightExtensionWrapper is the on-disk command a fleet grant names
// instead of an inline extension token. The wrapper reads the login keychain.
func PlaywrightExtensionWrapper() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".local", "bin", "playwright-mcp-extension")
	}
	return filepath.Join(home, ".local", "bin", "playwright-mcp-extension")
}

func redactPlaywrightExtensionServer(s MCPServer) MCPServer {
	hasToken := s.Env != nil && s.Env[PlaywrightExtensionTokenEnv] != ""
	cmd, args, prefix := unwrapStoredScratchCwd(s.Command, s.Args)
	launch := playwrightExtensionLaunch(cmd, args)
	if !hasToken && !launch {
		return s
	}
	if hasToken {
		env := maps.Clone(s.Env)
		delete(env, PlaywrightExtensionTokenEnv)
		if len(env) == 0 {
			s.Env = nil
		} else {
			s.Env = env
		}
	}
	if !launch || playwrightExtensionWrapperCommand(cmd) {
		return s
	}
	cmd = PlaywrightExtensionWrapper()
	args = dropExtensionLauncherArgs(args)
	if prefix == nil {
		s.Command = cmd
		s.Args = args
		return s
	}
	s.Command = "sh"
	wrapped := make([]string, 0, len(prefix)+1+len(args))
	wrapped = append(wrapped, prefix...)
	wrapped = append(wrapped, cmd)
	wrapped = append(wrapped, args...)
	s.Args = wrapped
	return s
}

func unwrapStoredScratchCwd(command string, args []string) (string, []string, []string) {
	if command != "sh" || len(args) < 5 {
		return command, args, nil
	}
	if args[0] != "-c" || args[1] != scratchCwdScript || args[2] != "sh" {
		return command, args, nil
	}
	return args[4], args[5:], args[:4]
}

func playwrightExtensionWrapperCommand(cmd string) bool {
	return filepath.Base(cmd) == "playwright-mcp-extension"
}

func playwrightExtensionLaunch(cmd string, args []string) bool {
	if playwrightExtensionWrapperCommand(cmd) {
		return true
	}
	blob := strings.ToLower(cmd + " " + strings.Join(args, " "))
	if !strings.Contains(blob, "playwright") {
		return false
	}
	for _, a := range args {
		if a == "--extension" {
			return true
		}
	}
	return false
}

func dropExtensionLauncherArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		switch {
		case a == "-y" || a == "--extension":
			continue
		case a == "@playwright/mcp" || strings.HasPrefix(a, "@playwright/mcp@"):
			continue
		default:
			out = append(out, a)
		}
	}
	return out
}

func tomlTableKey(trim string) (string, bool) {
	if !strings.HasPrefix(trim, "[") || !strings.HasSuffix(trim, "]") {
		return "", false
	}
	if strings.HasPrefix(trim, "[[") {
		return "", false
	}
	return strings.TrimSpace(trim[1 : len(trim)-1]), true
}

func tomlBareKV(trim string) (k, v string, ok bool) {
	if trim == "" || strings.HasPrefix(trim, "#") {
		return "", "", false
	}
	i := strings.IndexByte(trim, '=')
	if i < 0 {
		return "", "", false
	}
	k = strings.TrimSpace(trim[:i])
	v = strings.TrimSpace(trim[i+1:])
	if k == "" {
		return "", "", false
	}
	return k, v, true
}
