package core

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var shimTools = []string{"php", "composer", "node", "npm", "npx"}

const shimHeader = "#!/bin/sh\n# benchtop-shim\n"

type ShimsState struct {
	Installed bool     `json:"installed"`
	Dir       string   `json:"dir"`
	InPath    bool     `json:"inPath"`
	Tools     []string `json:"tools"`
	Export    string   `json:"export"`
}

func (m *Manager) ShimsDir() string {
	return filepath.Join(m.Home, "shims")
}

func (m *Manager) ShimsStatus() ShimsState {
	dir := m.ShimsDir()
	installed := true
	for _, t := range shimTools {
		if !isBenchtopShim(filepath.Join(dir, t)) {
			installed = false
			break
		}
	}
	inPath := false
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.Clean(p) == filepath.Clean(dir) {
			inPath = true
			break
		}
	}
	exportDir := dir
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(dir, home+"/") {
		exportDir = "$HOME" + dir[len(home):]
	}
	return ShimsState{
		Installed: installed,
		Dir:       dir,
		InPath:    inPath,
		Tools:     append([]string(nil), shimTools...),
		Export:    fmt.Sprintf(`export PATH="%s:$PATH"`, exportDir),
	}
}

func (m *Manager) InstallShims() (ShimsState, error) {
	exe, err := os.Executable()
	if err != nil {
		return ShimsState{}, err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := m.ShimsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ShimsState{}, err
	}
	for _, t := range shimTools {
		body := fmt.Sprintf("%sexec %s %s \"$@\"\n", shimHeader, shQuote(exe), t)
		if err := os.WriteFile(filepath.Join(dir, t), []byte(body), 0o755); err != nil {
			return ShimsState{}, err
		}
	}
	return m.ShimsStatus(), nil
}

func (m *Manager) RemoveShims() (ShimsState, error) {
	dir := m.ShimsDir()
	for _, t := range shimTools {
		p := filepath.Join(dir, t)
		if isBenchtopShim(p) {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return ShimsState{}, err
			}
		}
	}
	os.Remove(dir)
	return m.ShimsStatus(), nil
}

func isBenchtopShim(path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && strings.HasPrefix(string(data), shimHeader)
}

func lookPathNonShim(name string) (string, error) {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			dir = "."
		}
		p := filepath.Join(dir, name)
		st, err := os.Stat(p)
		if err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
			continue
		}
		if isBenchtopShim(p) {
			continue
		}
		return p, nil
	}
	return "", exec.ErrNotFound
}
