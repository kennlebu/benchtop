package core

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Dumps: when they are on, Caddy (or Nginx) gives PHP two variables:
//
//	VAR_DUMPER_FORMAT=server
//	VAR_DUMPER_SERVER=127.0.0.1:<dumps port>
//
// symfony/var-dumper (in Laravel and Symfony apps) then sends each dump()
// and dd() to that address, in the protocol of "server:dump". The
// dashboard listens there. A small PHP script reads each dump with the
// var-dumper of the project, so Benchtop needs no PHP code of its own in
// the app. When the dashboard does not run, var-dumper prints the dump in
// the page as usual.

const defaultDumpsPort = 9919

// maxDumps is how many dumps the dashboard keeps in memory.
const maxDumps = 300

// Dump is one dump() call.
type Dump struct {
	ID int `json:"id"`
	// Time is a Unix time in seconds.
	Time float64 `json:"time"`
	// Request groups the dumps of one request. var-dumper sends the dumps
	// of one request on one connection.
	Request string `json:"request,omitempty"`
	Method  string `json:"method,omitempty"`
	URL     string `json:"url,omitempty"`
	Host    string `json:"host,omitempty"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	// Name is the short file name that var-dumper shows, for example a view.
	Name  string `json:"name,omitempty"`
	Text  string `json:"text,omitempty"`
	Error string `json:"error,omitempty"`
}

var dumpStore struct {
	sync.Mutex
	list      []Dump
	next      int
	conns     int
	listening bool
	listenErr string
}

// DumpsState is the dumps part of the dashboard state.
type DumpsState struct {
	On        bool   `json:"on"`
	Port      int    `json:"port"`
	Listening bool   `json:"listening"`
	Error     string `json:"error,omitempty"`
	// Last is the ID of the newest dump, so the page knows when to fetch.
	Last  int `json:"last"`
	Count int `json:"count"`
	// Old lists the sites whose symfony/var-dumper is too old for dumps.
	Old []string `json:"old,omitempty"`
}

func (m *Manager) dumpsPort() int {
	if p := m.Config().DumpsPort; p > 0 {
		return p
	}
	return defaultDumpsPort
}

// oldVarDumper is true when the project of a site has a symfony/var-dumper
// older than 5.2. That version does not know the "server" format: it
// writes the dumps to the PHP-FPM log, so they would be lost.
func oldVarDumper(root string) bool {
	dir := strings.TrimSuffix(root, "/public")
	data, err := os.ReadFile(filepath.Join(dir, "vendor", "symfony", "var-dumper", "VarDumper.php"))
	return err == nil && !strings.Contains(string(data), "'server' ===")
}

// dumpsEnv is the variables that PHP gets for a site when dumps are on.
func (m *Manager) dumpsEnv(cfg Config, s Site) [][2]string {
	if !cfg.Dumps || oldVarDumper(s.Root) {
		return nil
	}
	port := cfg.DumpsPort
	if port <= 0 {
		port = defaultDumpsPort
	}
	return [][2]string{{"VAR_DUMPER_FORMAT", "server"}, {"VAR_DUMPER_SERVER", fmt.Sprintf("127.0.0.1:%d", port)}}
}

func (m *Manager) DumpsState() DumpsState {
	dumpStore.Lock()
	defer dumpStore.Unlock()
	st := DumpsState{On: m.Config().Dumps, Port: m.dumpsPort(), Listening: dumpStore.listening, Error: dumpStore.listenErr, Count: len(dumpStore.list)}
	if st.On {
		for _, s := range m.Sites() {
			if s.PHP != "" && oldVarDumper(s.Root) {
				st.Old = append(st.Old, s.Domains[0])
			}
		}
	}
	if n := len(dumpStore.list); n > 0 {
		st.Last = dumpStore.list[n-1].ID
	}
	return st
}

// SetDumps turns dumps on or off for all sites. Caddy reloads without a
// password.
func (m *Manager) SetDumps(on bool) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if err := m.updateConfig(func(c *Config) error { c.Dumps = on; return nil }); err != nil {
		return err
	}
	var errs []error
	if _, running := m.caddyRunning(); running {
		errs = append(errs, m.reloadCaddy())
	} else {
		errs = append(errs, m.writeCaddyfile())
	}
	errs = append(errs, m.applyNginx())
	return errors.Join(errs...)
}

// Dumps returns the dumps with an ID after "after", oldest first.
func (m *Manager) Dumps(after int) []Dump {
	dumpStore.Lock()
	defer dumpStore.Unlock()
	i := sort.Search(len(dumpStore.list), func(i int) bool { return dumpStore.list[i].ID > after })
	return append([]Dump{}, dumpStore.list[i:]...)
}

func (m *Manager) ClearDumps() {
	dumpStore.Lock()
	defer dumpStore.Unlock()
	dumpStore.list = nil
}

func addDump(d Dump) {
	dumpStore.Lock()
	defer dumpStore.Unlock()
	dumpStore.next++
	d.ID = dumpStore.next
	dumpStore.list = append(dumpStore.list, d)
	if n := len(dumpStore.list); n > maxDumps {
		dumpStore.list = append([]Dump(nil), dumpStore.list[n-maxDumps:]...)
	}
}

// ServeDumps receives dumps until the listener fails. The dashboard runs it.
func (m *Manager) ServeDumps() error {
	addr := fmt.Sprintf("127.0.0.1:%d", m.dumpsPort())
	ln, err := net.Listen("tcp", addr)
	dumpStore.Lock()
	dumpStore.listening = err == nil
	dumpStore.listenErr = ""
	if err != nil {
		dumpStore.listenErr = fmt.Sprintf("Benchtop cannot receive dumps: port %d is in use (%s)", m.dumpsPort(), portOwner(m.dumpsPort()))
	}
	dumpStore.Unlock()
	if err != nil {
		return err
	}
	decoder := m.path("php", "dump-decode.php")
	if err := os.WriteFile(decoder, []byte(dumpDecoder), 0o644); err != nil {
		return err
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		go m.readDumps(conn, decoder)
	}
}

// readDumps reads the dumps of one PHP request: var-dumper keeps one
// connection for each request. One decoder process reads them all.
func (m *Manager) readDumps(conn net.Conn, decoder string) {
	defer conn.Close()
	dumpStore.Lock()
	dumpStore.conns++
	group := fmt.Sprintf("r%d", dumpStore.conns)
	dumpStore.Unlock()
	in := bufio.NewReaderSize(conn, 64*1024)
	var dec *dumpDecoderProc
	defer func() {
		if dec != nil {
			dec.close()
		}
	}()
	for {
		line, err := readLongLine(in, 16<<20)
		if len(line) > 0 {
			if dec == nil {
				dec = startDumpDecoder(decoder)
			}
			d := dec.decode(line)
			d.Request = group
			addDump(d)
		}
		if err != nil {
			return
		}
	}
}

// readLongLine reads one line of any length up to max bytes. A longer line
// is cut, and the rest of it is skipped.
func readLongLine(r *bufio.Reader, max int) ([]byte, error) {
	var line []byte
	for {
		part, isPrefix, err := r.ReadLine()
		if len(line) < max {
			line = append(line, part...)
		}
		if err != nil || !isPrefix {
			return line, err
		}
	}
}

type dumpDecoderProc struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
	err string
}

func startDumpDecoder(script string) *dumpDecoderProc {
	versions := DiscoverPHP()
	if len(versions) == 0 {
		return &dumpDecoderProc{err: "Benchtop needs PHP to read dumps."}
	}
	// The newest PHP passes the platform check of most projects.
	cmd := exec.Command(phpBin(versions[len(versions)-1], "php"), "-d", "display_errors=stderr", "-d", "memory_limit=512M", script)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		return &dumpDecoderProc{err: "Benchtop could not start PHP to read dumps: " + err.Error()}
	}
	return &dumpDecoderProc{cmd: cmd, in: in, out: bufio.NewReaderSize(out, 64*1024)}
}

func (p *dumpDecoderProc) decode(line []byte) Dump {
	if p.err != "" {
		return Dump{Error: p.err}
	}
	if _, err := p.in.Write(append(line, '\n')); err != nil {
		p.err = "The PHP that reads dumps stopped."
		return Dump{Error: p.err}
	}
	reply, err := readLongLine(p.out, 32<<20)
	if err != nil && len(reply) == 0 {
		p.err = "The PHP that reads dumps stopped."
		return Dump{Error: p.err}
	}
	return parseDecoded(reply)
}

func (p *dumpDecoderProc) close() {
	if p.cmd == nil {
		return
	}
	p.in.Close()
	p.cmd.Wait()
}

// parseDecoded turns the reply of the decoder script into a Dump.
func parseDecoded(reply []byte) Dump {
	var r struct {
		Text    string `json:"text"`
		Error   string `json:"error"`
		Context struct {
			Timestamp float64 `json:"timestamp"`
			Request   struct {
				URI    string `json:"uri"`
				Method string `json:"method"`
			} `json:"request"`
			Source struct {
				Name string `json:"name"`
				File string `json:"file"`
				Line int    `json:"line"`
			} `json:"source"`
		} `json:"context"`
	}
	if err := json.Unmarshal(reply, &r); err != nil {
		return Dump{Error: "Benchtop could not read the reply of the dump reader: " + lastLines(string(reply), 3)}
	}
	c := r.Context
	d := Dump{
		Time: c.Timestamp, Method: c.Request.Method, URL: c.Request.URI,
		File: c.Source.File, Line: c.Source.Line, Name: c.Source.Name, Text: r.Text, Error: r.Error,
	}
	if u, err := url.Parse(d.URL); err == nil {
		d.Host = u.Hostname()
	}
	return d
}

// LaravelLog is the newest Laravel log of a project, or "". The root may be
// the public folder of the project.
func LaravelLog(root string) string {
	dir := filepath.Join(strings.TrimSuffix(root, "/public"), "storage", "logs")
	if p := filepath.Join(dir, "laravel.log"); exists(p) {
		return p
	}
	// The "daily" channel writes laravel-2026-11-20.log. The newest name sorts last.
	files, _ := filepath.Glob(filepath.Join(dir, "laravel-*.log"))
	if len(files) == 0 {
		return ""
	}
	sort.Strings(files)
	return files[len(files)-1]
}

// dumpDecoder reads one dump on each line of input and writes one JSON
// line for each. It finds the project from the source file of the dump and
// loads its Composer autoloader, so it reads the dump with the same
// var-dumper that wrote it. Symfony's own dump server allows the same two
// classes in unserialize.
const dumpDecoder = `<?php
// Created by Benchtop. It reads dumps that symfony/var-dumper sends.
$project = null;
while (($line = fgets(STDIN)) !== false) {
    echo json_encode(benchtop_decode(trim($line), $project), JSON_INVALID_UTF8_SUBSTITUTE | JSON_UNESCAPED_SLASHES | JSON_PARTIAL_OUTPUT_ON_ERROR), "\n";
    flush();
}

function benchtop_decode(string $line, ?string &$project): array
{
    $raw = base64_decode($line, true);
    if ($raw === false) {
        return ['error' => 'The dump is not in the var-dumper format.'];
    }
    // Read it without classes first, to find the project from the source file.
    $plain = @unserialize($raw, ['allowed_classes' => false]);
    if (!is_array($plain) || !isset($plain[1]) || !is_array($plain[1])) {
        return ['error' => 'The dump is not in the var-dumper format.'];
    }
    $out = ['context' => benchtop_context($plain[1])];
    if ($project === null) {
        $project = '';
        $dir = dirname((string) ($out['context']['source']['file'] ?? ''));
        while ($dir !== '' && $dir !== '/' && $dir !== '.') {
            if (is_file($dir.'/vendor/autoload.php')) {
                $project = $dir;
                require $dir.'/vendor/autoload.php';
                break;
            }
            $dir = dirname($dir);
        }
    }
    $data = 'Symfony\Component\VarDumper\Cloner\Data';
    if (!class_exists($data)) {
        $out['error'] = 'Benchtop could not find symfony/var-dumper in the project.';
        return $out;
    }
    $payload = @unserialize($raw, ['allowed_classes' => [$data, 'Symfony\Component\VarDumper\Cloner\Stub']]);
    if (!is_array($payload) || !(($payload[0] ?? null) instanceof $data)) {
        $out['error'] = 'Benchtop could not read this dump.';
        return $out;
    }
    $dumper = new Symfony\Component\VarDumper\Dumper\CliDumper();
    $dumper->setColors(false);
    $out['text'] = rtrim($dumper->dump($payload[0], true));
    return $out;
}

function benchtop_context(array $c): array
{
    $out = ['timestamp' => is_numeric($c['timestamp'] ?? null) ? (float) $c['timestamp'] : microtime(true)];
    foreach (['request' => ['uri', 'method'], 'source' => ['name', 'file', 'line']] as $group => $keys) {
        foreach ($keys as $key) {
            $v = $c[$group][$key] ?? null;
            if (is_scalar($v)) {
                $out[$group][$key] = $key === 'line' ? (int) $v : (string) $v;
            }
        }
    }
    return $out;
}
`
