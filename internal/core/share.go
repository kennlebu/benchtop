package core

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

// A share is a public URL for one site. Benchtop runs a Cloudflare quick
// tunnel ("cloudflared tunnel --url"). It needs no Cloudflare account. The
// URL changes each time the share starts.

// Share is one site that has a public URL now.
type Share struct {
	Site string `json:"site"`
	URL  string `json:"url"`
	PID  int    `json:"pid"`
}

const cloudflaredFormula = "cloudflared"

var tunnelURLRe = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)

func cloudflaredBin() string {
	return findBinary("", "/opt/homebrew/bin/cloudflared", "/usr/local/bin/cloudflared", "cloudflared")
}

// CloudflaredInstalled is true when the share link can work.
func CloudflaredInstalled() bool { return cloudflaredBin() != "" }

// ToolState is an optional tool that a feature needs, for the dashboard.
type ToolState struct {
	Installed    bool   `json:"installed"`
	Installing   bool   `json:"installing,omitempty"`
	InstallError string `json:"installError,omitempty"`
}

func (m *Manager) CloudflaredState() ToolState {
	return ToolState{Installed: CloudflaredInstalled(), Installing: m.isInstalling(cloudflaredFormula), InstallError: m.InstallError(cloudflaredFormula)}
}

func shareID(siteID string) string { return "share-" + siteID }

// findSite finds a site by ID or by one of its domains.
func (m *Manager) findSite(idOrDomain string) (Site, bool) {
	for _, s := range m.Sites() {
		if s.ID == idOrDomain || contains(s.Domains, idOrDomain) {
			return s, true
		}
	}
	return Site{}, false
}

// tunnelArgs sends the tunnel to Caddy on plain HTTP. The request keeps the
// public host name. Caddy gets a block for that name when the URL is known
// (see renderCaddyfile), so the app makes links that work for the visitor.
func tunnelArgs(cfg Config) []string {
	return []string{"tunnel", "--no-autoupdate", "--url", fmt.Sprintf("http://127.0.0.1:%d", cfg.HTTPPort)}
}

// ShareSite starts a public URL for a site and waits for it.
func (m *Manager) ShareSite(idOrDomain string) (Share, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	s, ok := m.findSite(idOrDomain)
	if !ok {
		return Share{}, fmt.Errorf("no site %q", idOrDomain)
	}
	bin := cloudflaredBin()
	if bin == "" {
		return Share{}, fmt.Errorf("cloudflared is not installed. Install it from the dashboard, or run: brew install %s", cloudflaredFormula)
	}
	if _, running := m.caddyRunning(); !running {
		return Share{}, fmt.Errorf("Caddy is stopped. Start it first, so the public URL has a site to show")
	}
	id := shareID(s.ID)
	if sh, ok := m.share(s.ID); ok {
		return sh, nil
	}
	// A new log for each share, so the URL that we read is the new one.
	os.Remove(m.extraLog(id))
	if err := m.spawn(id, bin, tunnelArgs(m.Config())...); err != nil {
		return Share{}, err
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if sh, ok := m.share(s.ID); ok && sh.URL != "" {
			if err := m.reloadCaddy(); err != nil {
				m.stopShare(s.ID)
				return Share{}, fmt.Errorf("caddy reload: %w", err)
			}
			return sh, nil
		}
		if _, running := m.extraRunning(id); !running {
			return Share{}, fmt.Errorf("cloudflared stopped:\n%s", m.logTail(id, 8))
		}
		time.Sleep(250 * time.Millisecond)
	}
	m.stopShare(s.ID)
	return Share{}, fmt.Errorf("Cloudflare did not give a URL in 30 seconds. See the %s log", id)
}

// share reads the state of one share from its PID file and its log.
func (m *Manager) share(siteID string) (Share, bool) {
	id := shareID(siteID)
	pid, running := m.extraRunning(id)
	if !running {
		return Share{}, false
	}
	data, _ := os.ReadFile(m.extraLog(id))
	return Share{Site: siteID, URL: tunnelURLRe.FindString(string(data)), PID: pid}, true
}

// Shares lists the sites that have a public URL now.
func (m *Manager) Shares() []Share {
	files, _ := filepath.Glob(m.path("run", "share-*.pid"))
	var out []Share
	for _, f := range files {
		siteID := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "share-"), ".pid")
		if sh, ok := m.share(siteID); ok {
			out = append(out, sh)
		} else {
			os.Remove(f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Site < out[j].Site })
	return out
}

// UnshareSite stops the public URL of a site.
func (m *Manager) UnshareSite(idOrDomain string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	siteID := idOrDomain
	if s, ok := m.findSite(idOrDomain); ok {
		siteID = s.ID
	}
	return m.stopShare(siteID)
}

func (m *Manager) stopShare(siteID string) error {
	id := shareID(siteID)
	pid, running := m.extraRunning(id)
	if running {
		if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
			return fmt.Errorf("stop the share of %s: %w", siteID, err)
		}
		if !waitDead(pid, 5*time.Second) {
			syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	os.Remove(m.extraPIDFile(id))
	if running {
		return m.reloadCaddy() // remove the block of the public host
	}
	return nil
}

func (m *Manager) stopAllShares() []error {
	var errs []error
	for _, sh := range m.Shares() {
		errs = append(errs, m.stopShare(sh.Site))
	}
	return errs
}

// shareLogs adds the log of each share that has run, for the log list.
func (m *Manager) shareLogs(files map[string]string) {
	logs, _ := filepath.Glob(m.path("logs", "share-*.log"))
	for _, f := range logs {
		files[strings.TrimSuffix(filepath.Base(f), ".log")] = f
	}
}
