// Package target maps a tool (Claude Code, OpenCode) and a scope to the
// folder that holds the tool's config, plugins and skills.
package target

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Tool is a supported target tool.
type Tool string

const (
	Claude   Tool = "claude"
	OpenCode Tool = "opencode"
)

// ParseTool checks s names a supported tool.
func ParseTool(s string) (Tool, error) {
	switch t := Tool(s); t {
	case Claude, OpenCode:
		return t, nil
	}
	return "", fmt.Errorf("invalid target %q (want %q or %q)", s, Claude, OpenCode)
}

// Scope says whether config lives in the user's home or in the project.
type Scope string

const (
	User  Scope = "user"
	Local Scope = "local"
)

// ParseScope checks s names a scope; "" means User, the manifest default.
func ParseScope(s string) (Scope, error) {
	switch sc := Scope(s); sc {
	case "":
		return User, nil
	case User, Local:
		return sc, nil
	}
	return "", fmt.Errorf("invalid scope %q (want %q or %q)", s, User, Local)
}

// Env holds the folders that tool folders are built from.
type Env struct {
	Home      string
	ConfigDir string // XDG config home, ~/.config unless overridden
	Cwd       string
}

// LoadEnv reads Env from the process.
func LoadEnv() (Env, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return Env{}, errors.New("cannot determine home folder (HOME not set)")
	}
	cfg, err := os.UserConfigDir()
	if err != nil || cfg == "" {
		cfg = filepath.Join(home, ".config")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return Env{}, fmt.Errorf("cannot determine working folder: %w", err)
	}
	return Env{Home: home, ConfigDir: cfg, Cwd: cwd}, nil
}

// Dir returns the tool's config folder for a scope:
//
//	claude:   user -> ~/.claude,          local -> <cwd>/.claude
//	opencode: user -> ~/.config/opencode, local -> <cwd>/.opencode
func (e Env) Dir(t Tool, s Scope) string {
	if s == Local {
		return filepath.Join(e.Cwd, "."+string(t))
	}
	if t == OpenCode {
		return filepath.Join(e.ConfigDir, "opencode")
	}
	return filepath.Join(e.Home, ".claude")
}

// SkillsDir returns <dir>/skills. The layout is the same for every tool.
func SkillsDir(dir string) string {
	return filepath.Join(dir, "skills")
}
