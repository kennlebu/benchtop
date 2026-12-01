package core

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SiteFix is a one-click fix for a site problem.
type SiteFix struct {
	Label string `json:"label"`
	// Action is "set-root" (Value is the new root), "choose-root" (pick a
	// new root folder), "start" (Value is a service ID), "set-php" (Value
	// is a PHP version), "create-index" or "hosts" (sync /etc/hosts).
	Action string `json:"action"`
	Value  string `json:"value"`
}

type SiteHint struct {
	Level   string   `json:"level"` // "error" or "warn"
	Message string   `json:"message"`
	Fix     *SiteFix `json:"fix,omitempty"`
}

// inHosts tells if /etc/hosts has a line for the domain.
func inHosts(hosts, domain string) bool {
	for _, line := range strings.Split(hosts, "\n") {
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		f := strings.Fields(line)
		for _, name := range f[min(1, len(f)):] {
			if name == domain {
				return true
			}
		}
	}
	return false
}

// subdomainHint tells when the subdomains of a site cannot work, because
// the wildcard DNS does not answer for them.
func subdomainHint(m *Manager, s Site) *SiteHint {
	var wild string
	for _, h := range s.Hosts() {
		if strings.HasPrefix(h, "*.") {
			wild = h
			break
		}
	}
	// A parked site has subdomains on by default. It gets no hint, because
	// the user did not ask for them.
	if wild == "" || s.Parked != "" || m.wildcardCovers("x"+wild[1:]) {
		return nil
	}
	if _, running := m.extraRunning("dns"); !running {
		return &SiteHint{Level: "warn", Message: "Subdomains such as " + "api" + wild[1:] + " need wildcard domains.",
			Fix: &SiteFix{Label: "Turn on wildcard domains", Action: "start", Value: "dns"}}
	}
	tld := wild[strings.LastIndex(wild, ".")+1:]
	return &SiteHint{Level: "warn", Message: "Subdomains need the domain ending ." + tld + ". Add it in the menu of the Wildcard domains card."}
}

func proxyReachable(target string) bool {
	u, err := url.Parse(target)
	if err != nil || u.Hostname() == "" {
		return false
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(u.Hostname(), port), 150*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func indexName(s Site) string {
	if s.PHP != "" {
		return "index.php"
	}
	return "index.html"
}

// CreateSiteIndex writes a starter index file into the root of a site that
// has none. It never overwrites a file.
func (m *Manager) CreateSiteIndex(id string) (string, error) {
	s, ok := m.findSite(id)
	if !ok {
		return "", fmt.Errorf("no site %q", id)
	}
	if s.Proxy != "" || s.Root == "" {
		return "", fmt.Errorf("%s has no root folder", s.Domains[0])
	}
	if st, err := os.Stat(s.Root); err != nil || !st.IsDir() {
		return "", fmt.Errorf("the root folder %s does not exist", s.Root)
	}
	path := filepath.Join(s.Root, indexName(s))
	body := fmt.Sprintf("<!doctype html>\n<title>%s</title>\n<h1>%s works</h1>\n", s.Domains[0], s.Domains[0])
	if s.PHP != "" {
		body = fmt.Sprintf("<?php\n\necho '<h1>%s works on PHP ' . PHP_VERSION . '</h1>';\n", s.Domains[0])
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if os.IsExist(err) {
			return "", fmt.Errorf("%s already exists", path)
		}
		return "", err
	}
	defer f.Close()
	if _, err := f.WriteString(body); err != nil {
		return "", err
	}
	return path, nil
}

func (m *Manager) SiteHealth(s Site, running map[string]bool) []SiteHint {
	hints := []SiteHint{}
	if s.Proxy == "" {
		if st, err := os.Stat(s.Root); err != nil || !st.IsDir() {
			return []SiteHint{{Level: "error", Message: "The root folder does not exist.",
				Fix: &SiteFix{Label: "Choose folder…", Action: "choose-root"}}}
		}
	}
	if d := s.Domains[0]; !strings.HasSuffix(d, ".localhost") && d != "localhost" && !strings.HasPrefix(d, "*.") && !m.wildcardCovers(d) {
		if hosts, err := os.ReadFile(hostsFile); err == nil && !inHosts(string(hosts), d) {
			hints = append(hints, SiteHint{Level: "warn", Message: "This domain is not in /etc/hosts yet, so the browser cannot find it.",
				Fix: &SiteFix{Label: "Sync /etc/hosts", Action: "hosts"}})
		}
	}
	if wild := subdomainHint(m, s); wild != nil {
		hints = append(hints, *wild)
	}
	if s.Proxy != "" {
		if !proxyReachable(s.Proxy) {
			hints = append(hints, SiteHint{Level: "warn", Message: fmt.Sprintf("Nothing listens on %s yet. Start the app's dev server.", s.Proxy)})
		}
		return hints
	}
	if s.Server == "nginx" {
		if !(&nginxService{}).Installed() {
			hints = append(hints, SiteHint{Level: "error", Message: "This site uses Nginx, but Nginx is not installed. Install it on the Services page."})
		} else if _, up := m.extraRunning("nginx"); running["caddy"] && !up {
			hints = append(hints, SiteHint{Level: "error", Message: "Nginx is stopped, so this site gives a 502 error.",
				Fix: &SiteFix{Label: "Start Nginx", Action: "start", Value: "nginx"}})
		}
	}
	project := s.Root
	if filepath.Base(project) == "public" {
		project = filepath.Dir(project)
	}
	if want := phpVersionFile(project); want != "" && s.PHP != "" && want != s.PHP {
		hint := SiteHint{Level: "warn", Message: fmt.Sprintf(".php-version asks for PHP %s, but this site uses PHP %s.", want, s.PHP)}
		if _, ok := findPHP(want); ok {
			hint.Fix = &SiteFix{Label: "Use PHP " + want, Action: "set-php", Value: want}
		}
		hints = append(hints, hint)
	}
	if s.PHP != "" {
		id := "php-" + s.PHP
		if _, ok := findPHP(s.PHP); !ok {
			hints = append(hints, SiteHint{Level: "error", Message: fmt.Sprintf("PHP %s is not installed. Run: brew install php@%s", s.PHP, s.PHP)})
		} else if running["caddy"] && !running[id] {
			hints = append(hints, SiteHint{Level: "error", Message: fmt.Sprintf("PHP %s is stopped, so PHP pages give a 502 error.", s.PHP),
				Fix: &SiteFix{Label: "Start PHP " + s.PHP, Action: "start", Value: id}})
		}
	}
	hasIndex := exists(filepath.Join(s.Root, "index.html")) || exists(filepath.Join(s.Root, "index.htm")) ||
		(s.PHP != "" && exists(filepath.Join(s.Root, "index.php")))
	if !hasIndex {
		pub := filepath.Join(s.Root, "public")
		if exists(filepath.Join(pub, "index.php")) || exists(filepath.Join(pub, "index.html")) {
			hints = append(hints, SiteHint{Level: "warn", Message: "No index file in the root, so / gives a 404. The app is probably in public/.",
				Fix: &SiteFix{Label: "Use public/", Action: "set-root", Value: pub}})
		} else if s.PHP == "" && exists(filepath.Join(s.Root, "index.php")) {
			hint := SiteHint{Level: "warn", Message: "This site has index.php, but no PHP version is set."}
			if php := DiscoverPHP(); len(php) > 0 {
				v := php[len(php)-1].Key
				hint.Fix = &SiteFix{Label: "Use PHP " + v, Action: "set-php", Value: v}
			}
			hints = append(hints, hint)
		} else {
			hints = append(hints, SiteHint{Level: "warn", Message: "No index file in the root, so / gives a 404.",
				Fix: &SiteFix{Label: "Create " + indexName(s), Action: "create-index"}})
		}
	}
	return hints
}
