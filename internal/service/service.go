// Package service installs the sidecar as a background service of the logged-in user: a
// periodic sync, a daily reminder and, when switched on, the twice-weekly search for open
// work. On macOS these are launchd agents, on Linux systemd user timers.
package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	syncLabel    = "com.shipline.sync"
	remindLabel  = "com.shipline.remind"
	extractLabel = "com.shipline.extract"
	// SyncEvery is how often the sync runs, in seconds.
	SyncEvery = 1800
)

// ParseTime reads "HH:MM".
func ParseTime(text string) (hour, minute int, err error) {
	parts := strings.Split(text, ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("%q is not a time like 13:00", text)
	}
	hour, errH := strconv.Atoi(parts[0])
	minute, errM := strconv.Atoi(parts[1])
	if errH != nil || errM != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("%q is not a time like 13:00", text)
	}
	return hour, minute, nil
}

func plist(label, binary, logPath string, args []string, schedule string) string {
	var argv strings.Builder
	for _, arg := range append([]string{binary}, args...) {
		fmt.Fprintf(&argv, "    <string>%s</string>\n", xmlEscape(arg))
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
%s  </array>
%s  <key>StandardOutPath</key>
  <string>%s</string>
  <key>StandardErrorPath</key>
  <string>%s</string>
</dict>
</plist>
`, label, argv.String(), schedule, xmlEscape(logPath), xmlEscape(logPath))
}

func xmlEscape(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
}

// SyncPlist is the launchd agent that syncs at login and every half hour.
func SyncPlist(binary, logPath string) string {
	schedule := fmt.Sprintf("  <key>RunAtLoad</key>\n  <true/>\n  <key>StartInterval</key>\n  <integer>%d</integer>\n", SyncEvery)
	return plist(syncLabel, binary, logPath, []string{"sync", "--quiet"}, schedule)
}

// RemindPlist is the launchd agent that reminds once a day.
func RemindPlist(binary, logPath string, hour, minute int) string {
	schedule := fmt.Sprintf("  <key>StartCalendarInterval</key>\n  <dict>\n    <key>Hour</key>\n    <integer>%d</integer>\n    <key>Minute</key>\n    <integer>%d</integer>\n  </dict>\n", hour, minute)
	return plist(remindLabel, binary, logPath, []string{"remind"}, schedule)
}

// ExtractPlist is the launchd agent that looks for open work on Mondays and Thursdays at 10:30.
// launchd runs a missed start once when the machine wakes.
func ExtractPlist(binary, logPath string) string {
	day := func(weekday int) string {
		return fmt.Sprintf("    <dict>\n      <key>Weekday</key>\n      <integer>%d</integer>\n      <key>Hour</key>\n      <integer>10</integer>\n      <key>Minute</key>\n      <integer>30</integer>\n    </dict>\n", weekday)
	}
	schedule := "  <key>StartCalendarInterval</key>\n  <array>\n" + day(1) + day(4) + "  </array>\n"
	return plist(extractLabel, binary, logPath, []string{"extract"}, schedule)
}

// Unit is one systemd user unit file.
type Unit struct{ Name, Body string }

// SystemdUnits are the services and timers for Linux.
func SystemdUnits(binary string, hour, minute int, remind, extract bool) []Unit {
	units := []Unit{
		{"shipline-sync.service", fmt.Sprintf("[Unit]\nDescription=Shipline: sync local projects\n\n[Service]\nType=oneshot\nExecStart=%s sync --quiet\n", binary)},
		{"shipline-sync.timer", fmt.Sprintf("[Unit]\nDescription=Shipline: sync every half hour\n\n[Timer]\nOnBootSec=2min\nOnUnitActiveSec=%ds\n\n[Install]\nWantedBy=timers.target\n", SyncEvery)},
	}
	if remind {
		units = append(units,
			Unit{"shipline-remind.service", fmt.Sprintf("[Unit]\nDescription=Shipline: daily reminder\n\n[Service]\nType=oneshot\nExecStart=%s remind\n", binary)},
			Unit{"shipline-remind.timer", fmt.Sprintf("[Unit]\nDescription=Shipline: daily reminder\n\n[Timer]\nOnCalendar=*-*-* %02d:%02d:00\nPersistent=true\n\n[Install]\nWantedBy=timers.target\n", hour, minute)},
		)
	}
	if extract {
		units = append(units,
			Unit{"shipline-extract.service", fmt.Sprintf("[Unit]\nDescription=Shipline: look for open work\n\n[Service]\nType=oneshot\nExecStart=%s extract\n", binary)},
			Unit{"shipline-extract.timer", "[Unit]\nDescription=Shipline: look for open work twice a week\n\n[Timer]\nOnCalendar=Mon,Thu *-*-* 10:30:00\nPersistent=true\n\n[Install]\nWantedBy=timers.target\n"},
		)
	}
	return units
}

func command(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return nil
}

// Install writes and starts the service for this platform. remindAt may be empty for no
// reminder; extract adds the twice-weekly search for open work. It replaces an earlier
// installation, and removes the jobs that are no longer wanted.
func Install(binary, remindAt string, extract bool) ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("find the home directory: %w", err)
	}
	hour, minute := 0, 0
	if remindAt != "" {
		if hour, minute, err = ParseTime(remindAt); err != nil {
			return nil, err
		}
	}
	var written []string
	switch runtime.GOOS {
	case "darwin":
		agents := filepath.Join(home, "Library", "LaunchAgents")
		logs := filepath.Join(home, "Library", "Logs", "shipline.log")
		if err := os.MkdirAll(agents, 0o755); err != nil {
			return nil, fmt.Errorf("create %s: %w", agents, err)
		}
		files := map[string]string{syncLabel: SyncPlist(binary, logs)}
		if remindAt != "" {
			files[remindLabel] = RemindPlist(binary, logs, hour, minute)
		}
		if extract {
			files[extractLabel] = ExtractPlist(binary, logs)
		}
		domain := "gui/" + strconv.Itoa(os.Getuid())
		for _, label := range []string{syncLabel, remindLabel, extractLabel} {
			path := filepath.Join(agents, label+".plist")
			// An agent that is not loaded makes bootout fail; that is fine.
			_ = exec.Command("launchctl", "bootout", domain+"/"+label).Run()
			body, wanted := files[label]
			if !wanted {
				if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
					return written, fmt.Errorf("remove %s: %w", path, err)
				}
				continue
			}
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				return written, fmt.Errorf("write %s: %w", path, err)
			}
			if err := command("launchctl", "bootstrap", domain, path); err != nil {
				return written, err
			}
			written = append(written, path)
		}
	case "linux":
		dir := filepath.Join(home, ".config", "systemd", "user")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create %s: %w", dir, err)
		}
		// Timers that are no longer wanted are switched off before their files are replaced.
		_ = exec.Command("systemctl", "--user", "disable", "--now", "shipline-remind.timer", "shipline-extract.timer").Run()
		for _, unit := range SystemdUnits(binary, hour, minute, remindAt != "", extract) {
			path := filepath.Join(dir, unit.Name)
			if err := os.WriteFile(path, []byte(unit.Body), 0o644); err != nil {
				return written, fmt.Errorf("write %s: %w", path, err)
			}
			written = append(written, path)
		}
		if err := command("systemctl", "--user", "daemon-reload"); err != nil {
			return written, err
		}
		timers := []string{"shipline-sync.timer"}
		if remindAt != "" {
			timers = append(timers, "shipline-remind.timer")
		}
		if extract {
			timers = append(timers, "shipline-extract.timer")
		}
		if err := command("systemctl", append([]string{"--user", "enable", "--now"}, timers...)...); err != nil {
			return written, err
		}
	default:
		return nil, fmt.Errorf("no service support on %s yet: run `shipline sync` from your own scheduler", runtime.GOOS)
	}
	return written, nil
}

// Uninstall stops and removes the service.
func Uninstall() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("find the home directory: %w", err)
	}
	var removed []string
	var files []string
	switch runtime.GOOS {
	case "darwin":
		domain := "gui/" + strconv.Itoa(os.Getuid())
		for _, label := range []string{syncLabel, remindLabel, extractLabel} {
			_ = exec.Command("launchctl", "bootout", domain+"/"+label).Run()
			files = append(files, filepath.Join(home, "Library", "LaunchAgents", label+".plist"))
		}
	case "linux":
		_ = exec.Command("systemctl", "--user", "disable", "--now", "shipline-sync.timer", "shipline-remind.timer", "shipline-extract.timer").Run()
		for _, unit := range SystemdUnits("", 0, 0, true, true) {
			files = append(files, filepath.Join(home, ".config", "systemd", "user", unit.Name))
		}
	default:
		return nil, fmt.Errorf("no service support on %s", runtime.GOOS)
	}
	for _, path := range files {
		if err := os.Remove(path); err == nil {
			removed = append(removed, path)
		} else if !os.IsNotExist(err) {
			return removed, fmt.Errorf("remove %s: %w", path, err)
		}
	}
	return removed, nil
}
