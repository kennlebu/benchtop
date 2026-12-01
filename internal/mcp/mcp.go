// Package mcp is a Model Context Protocol server on stdin and stdout. AI
// coding tools use it to read the state of Benchtop: services, sites, logs
// and dumps. It only reads. It cannot start, stop or change anything.
package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/kennlebu/benchtop/internal/core"
)

const protocolVersion = "2025-06-18"

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type tool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
	run         func(args map[string]any) (any, error)
}

// Serve answers requests until the input ends. Each message is one line of JSON.
func Serve(m *core.Manager, version string, in io.Reader, out io.Writer) error {
	tools := toolList(m)
	enc := json.NewEncoder(out)
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 16<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			enc.Encode(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}})
			continue
		}
		if len(req.ID) == 0 {
			continue // a notification, for example notifications/initialized
		}
		result, rerr := handle(req, tools, version)
		resp := response{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rerr}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return sc.Err()
}

func handle(req request, tools []tool, version string) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(req.Params, &p)
		v := protocolVersion
		if p.ProtocolVersion != "" && p.ProtocolVersion < protocolVersion {
			v = p.ProtocolVersion // answer with the older version that the client knows
		}
		return map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "benchtop", "title": "Benchtop", "version": version},
			"instructions": "Benchtop runs the local PHP stack on this Mac (Caddy, PHP-FPM, databases, Mailpit). " +
				"Use these tools to see which services run, which site serves a folder, and to read logs and dump() output. The tools only read.",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": tools}, nil
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{-32602, "invalid params"}
		}
		for _, t := range tools {
			if t.Name != p.Name {
				continue
			}
			if p.Arguments == nil {
				p.Arguments = map[string]any{}
			}
			v, err := t.run(p.Arguments)
			if err != nil {
				return textResult(err.Error(), true), nil
			}
			if s, ok := v.(string); ok {
				return textResult(s, false), nil
			}
			data, _ := json.MarshalIndent(v, "", "  ")
			return textResult(string(data), false), nil
		}
		return nil, &rpcError{-32602, "unknown tool " + p.Name}
	}
	return nil, &rpcError{-32601, "method not found: " + req.Method}
}

func textResult(text string, isError bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isError}
}

func schema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var readOnly = map[string]any{"readOnlyHint": true, "openWorldHint": false}

func str(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return strings.TrimSpace(s)
}

func num(args map[string]any, key string, def, max int) int {
	n := def
	if f, ok := args[key].(float64); ok && f > 0 {
		n = int(f)
	}
	if n > max {
		n = max
	}
	return n
}

func toolList(m *core.Manager) []tool {
	list := []tool{
		{
			Name: "status", Title: "Service status",
			Description: "List the Benchtop services (Caddy, each PHP-FPM version, databases, Mailpit, FTP) with version, state and details.",
			InputSchema: schema(map[string]any{}),
			run: func(map[string]any) (any, error) {
				type svc struct {
					ID        string   `json:"id"`
					Name      string   `json:"name"`
					Version   string   `json:"version,omitempty"`
					Installed bool     `json:"installed"`
					Running   bool     `json:"running"`
					Detail    string   `json:"detail,omitempty"`
					UsedBy    []string `json:"usedBy,omitempty"`
					Update    string   `json:"updateAvailable,omitempty"`
				}
				var out []svc
				for _, s := range m.Status() {
					if !s.Installed && len(s.UsedBy) == 0 {
						continue
					}
					out = append(out, svc{s.ID, s.Name, s.Version, s.Installed, s.Running, s.Detail, s.UsedBy, s.Update})
				}
				return out, nil
			},
		},
		{
			Name: "sites", Title: "Sites",
			Description: "List the local sites: URL, domains, project folder, PHP version, web server, problems that Benchtop found, and the public share URL if there is one.",
			InputSchema: schema(map[string]any{}),
			run:         func(map[string]any) (any, error) { return sites(m), nil },
		},
		{
			Name: "php_for_folder", Title: "PHP and Node for a folder",
			Description: "Tell which PHP and Node versions Benchtop uses for a project folder, and why (site, .php-version, composer.json, .nvmrc). Use it before you run php, composer or npm for a project.",
			InputSchema: schema(map[string]any{"path": map[string]any{"type": "string", "description": "Absolute path of the project folder"}}, "path"),
			run: func(args map[string]any) (any, error) {
				dir := str(args, "path")
				if !strings.HasPrefix(dir, "/") {
					return nil, fmt.Errorf("path must be absolute")
				}
				out := map[string]any{}
				if v, reason, err := m.PHPForDir(dir); err != nil {
					out["phpError"] = err.Error()
				} else {
					out["php"] = map[string]any{"version": v.Full, "reason": reason, "binary": strings.TrimSuffix(v.FPM, "sbin/php-fpm") + "bin/php"}
				}
				if n, reason, err := core.NodeForDir(dir); err != nil {
					out["nodeError"] = err.Error()
				} else {
					out["node"] = map[string]any{"version": n.Version, "from": n.From, "reason": reason, "bin": n.Bin}
				}
				out["hint"] = "In a terminal, 'benchtop php', 'benchtop composer' and 'benchtop npm' use these versions."
				return out, nil
			},
		},
		{
			Name: "list_logs", Title: "Log names",
			Description: "List the logs that read_log can read: caddy, php-8.3, mysql-8.4, site-<id> (access log), laravel-<id> (Laravel log of a site), share-<id>, and more.",
			InputSchema: schema(map[string]any{}),
			run:         func(map[string]any) (any, error) { return m.LogFiles(), nil },
		},
		{
			Name: "read_log", Title: "Read a log",
			Description: "Read the last lines of a log. Get the names from list_logs. For a Laravel error, read laravel-<site id>.",
			InputSchema: schema(map[string]any{
				"name":  map[string]any{"type": "string", "description": "Log name from list_logs"},
				"lines": map[string]any{"type": "integer", "description": "Number of lines, 100 by default, 1000 at most"},
			}, "name"),
			run: func(args map[string]any) (any, error) {
				text, err := m.TailLog(str(args, "name"), num(args, "lines", 100, 1000))
				if err == nil && text == "" {
					text = "(the log is empty)"
				}
				return text, err
			},
		},
		{
			Name: "service_env", Title: "Connection settings",
			Description: "Get the Laravel .env lines (host, port, user) to connect to a service, for example mysql-8.4, postgres-17, redis or mailpit. Get the IDs from status.",
			InputSchema: schema(map[string]any{"service": map[string]any{"type": "string", "description": "Service ID from status"}}, "service"),
			run:         func(args map[string]any) (any, error) { return m.ServiceEnv(str(args, "service")) },
		},
		{
			Name: "recent_dumps", Title: "Recent dumps",
			Description: "Read the newest dump() and dd() output that Benchtop caught, with the request URL and the source file and line. Dumps must be on in the dashboard, and the dashboard must run.",
			InputSchema: schema(map[string]any{"limit": map[string]any{"type": "integer", "description": "Number of dumps, 20 by default, 100 at most"}}),
			run:         func(args map[string]any) (any, error) { return recentDumps(m, num(args, "limit", 20, 100)) },
		},
	}
	for i := range list {
		list[i].Annotations = readOnly
	}
	return list
}

func sites(m *core.Manager) any {
	running := map[string]bool{}
	for _, s := range m.Status() {
		running[s.ID] = s.Running
	}
	shares := map[string]string{}
	for _, sh := range m.Shares() {
		shares[sh.Site] = sh.URL
	}
	type site struct {
		ID       string   `json:"id"`
		URL      string   `json:"url"`
		Domains  []string `json:"domains"`
		Root     string   `json:"root,omitempty"`
		Proxy    string   `json:"proxy,omitempty"`
		PHP      string   `json:"php,omitempty"`
		Server   string   `json:"server"`
		Parked   bool     `json:"parked,omitempty"`
		Problems []string `json:"problems,omitempty"`
		Share    string   `json:"publicUrl,omitempty"`
	}
	var out []site
	for _, s := range m.Sites() {
		st := site{ID: s.ID, URL: core.SiteURL(s), Domains: s.Domains, Root: s.Root, Proxy: s.Proxy, PHP: s.PHP, Server: "caddy", Parked: s.Parked != "", Share: shares[s.ID]}
		if s.Proxy == "" && s.PHP == "" {
			st.PHP = "none (static)"
		}
		if s.Server != "" {
			st.Server = s.Server
		}
		for _, h := range m.SiteHealth(s, running) {
			st.Problems = append(st.Problems, h.Message)
		}
		out = append(out, st)
	}
	return out
}

// recentDumps asks the dashboard, because the dumps live in its memory.
func recentDumps(m *core.Manager, limit int) (any, error) {
	if !m.Config().Dumps {
		return nil, fmt.Errorf("dumps are off. Turn them on in the Benchtop dashboard, on the Dumps page")
	}
	client := http.Client{Timeout: 3 * time.Second}
	res, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/dumps", m.Config().UIPort))
	if err != nil {
		return nil, fmt.Errorf("the Benchtop dashboard does not run, so no dumps are caught. Start it with: benchtop ui --background")
	}
	defer res.Body.Close()
	var body struct {
		Dumps []core.Dump `json:"dumps"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return nil, err
	}
	list := body.Dumps
	if len(list) > limit {
		list = list[len(list)-limit:]
	}
	if len(list) == 0 {
		return "No dumps yet.", nil
	}
	return list, nil
}

// Run serves on the process stdin and stdout.
func Run(m *core.Manager, version string) error {
	return Serve(m, version, os.Stdin, os.Stdout)
}
