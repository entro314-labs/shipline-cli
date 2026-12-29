// Package config holds the sidecar's settings and where it keeps its files.
//
// Everything lives outside the project folders: the config (with the device token) in
// ~/.config/shipline, and the cached state in ~/.cache/shipline. Both honour the XDG
// variables.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// DefaultURL is the Shipline instance a fresh login talks to.
const DefaultURL = "https://ship.entro314.com"

// Config is the sidecar's settings file.
type Config struct {
	// URL of the Shipline instance.
	URL string `json:"url"`
	// Token is the device token from `shipline login`.
	Token string `json:"token"`
	// Roots are the folders whose direct children are projects, e.g. ~/DevFolder/My-Projects.
	Roots []string `json:"roots"`
	// RemindAt is the local time of the daily reminder, "HH:MM". Empty means no reminder.
	RemindAt string `json:"remindAt"`
	// GitHub adds visibility, licence, releases and workflow results through the gh CLI.
	GitHub bool `json:"github"`
	// Machine is a random id for this computer, made up on its first sync. Shipline keeps it with
	// each folder snapshot, so a sync from here drops only this computer's missing folders and
	// never another computer's.
	Machine string `json:"machine,omitempty"`
	// Extract runs `shipline extract` on Mondays and Thursdays. It starts Claude Code on this
	// machine and so spends the owner's Claude usage; it is off until switched on.
	Extract bool `json:"extract"`
	// ExtractWith is the agent that does the reading: "claude" or "codex". Empty means Claude
	// Code when it is installed, and Codex only when it is not.
	ExtractWith string `json:"extractWith,omitempty"`
	// HandoffReminder lets the Stop hook of a coding agent say once per session that work was
	// committed in a slot's project and no handoff was written today. Off until switched on.
	HandoffReminder bool `json:"handoffReminder,omitempty"`
}

func home() (string, error) {
	dir, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find the home directory: %w", err)
	}
	return dir, nil
}

func xdg(variable, fallback string) (string, error) {
	if dir := os.Getenv(variable); dir != "" {
		return filepath.Join(dir, "shipline"), nil
	}
	dir, err := home()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, fallback, "shipline"), nil
}

// Dir is where the config file lives.
func Dir() (string, error) { return xdg("XDG_CONFIG_HOME", ".config") }

// CacheDir is where the cached state lives.
func CacheDir() (string, error) { return xdg("XDG_CACHE_HOME", ".cache") }

// Path is the config file.
func Path() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// Load reads the config. A missing file is an empty config pointed at DefaultURL.
func Load() (Config, error) {
	cfg := Config{URL: DefaultURL}
	path, err := Path()
	if err != nil {
		return cfg, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("%s is not valid JSON: %w", path, err)
	}
	if cfg.URL == "" {
		cfg.URL = DefaultURL
	}
	return cfg, nil
}

// NewMachine makes up the id of a computer: sixteen random hex digits, nothing about the machine.
func NewMachine() (string, error) {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("make an id for this computer: %w", err)
	}
	return hex.EncodeToString(raw), nil
}

// Save writes the config, readable by the owner only: it holds the device token.
func Save(cfg Config) error {
	path, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode the config: %w", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// ExpandHome turns a leading ~ into the home directory.
func ExpandHome(path string) (string, error) {
	if path != "~" && !(len(path) > 1 && path[0] == '~' && path[1] == filepath.Separator) {
		return path, nil
	}
	dir, err := home()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, path[1:]), nil
}
