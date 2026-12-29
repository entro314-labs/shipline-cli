// Command shipline is the Shipline CLI: it scans the project folders on this machine,
// syncs what it finds with a Shipline instance, and keeps enough of the answer locally for the
// Claude Code session hook and the daily reminder to work without the network.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/entro314-labs/shipline-cli/internal/agentsetup"
	"github.com/entro314-labs/shipline-cli/internal/api"
	"github.com/entro314-labs/shipline-cli/internal/config"
	"github.com/entro314-labs/shipline-cli/internal/doctor"
	"github.com/entro314-labs/shipline-cli/internal/extract"
	"github.com/entro314-labs/shipline-cli/internal/hook"
	"github.com/entro314-labs/shipline-cli/internal/mcpbridge"
	"github.com/entro314-labs/shipline-cli/internal/quiet"
	"github.com/entro314-labs/shipline-cli/internal/scan"
	"github.com/entro314-labs/shipline-cli/internal/service"
	"github.com/entro314-labs/shipline-cli/internal/state"
)

// version is set at build time with -ldflags "-X main.version=…". A binary made by
// "go install …@v0.4.0" has no such flag and takes its version from the module (see versionOf).
var version = "dev"

// versionOf is the version to print: the one set at build time, or the module's when the binary
// came from "go install" at a tag, or "dev" for a build from a working folder.
func versionOf(set string, info *debug.BuildInfo, ok bool) string {
	if set != "dev" || !ok {
		return set
	}
	if module := info.Main.Version; module != "" && module != "(devel)" {
		return strings.TrimPrefix(module, "v")
	}
	return set
}

// usage lists every command with the first sentence of its row in README.md, in the same order
// and words; code marks are left out, since this is printed to a terminal.
const usage = `shipline: the Shipline CLI, the half of Shipline that runs on your computer

Usage:
  shipline login [--url URL] [--name NAME]   Signs this machine in with a device code you approve in
                                             the browser
  shipline roots [add|remove PATH]           The folders whose children are projects
  shipline sync [--github] [--quiet]         Scans every folder under the roots (git facts, README
                                             head; with --github, visibility, licence, releases and
                                             workflow results through gh), stores them as dated
                                             snapshots, and refreshes the cache
  shipline status                            What is configured and when it last synced
  shipline scan PATH [--github]              The facts of one folder as JSON
  shipline ops                               Every operation of the account, with its description
  shipline op NAME [JSON]                    Runs one, e.g. shipline op item.add
                                             '{"slug":"boats","lane":"parking","text":"Dark mode"}'
  shipline hook session-start [--format claude|agy|gemini]
                                             The SessionStart hook of a coding agent: prints the
                                             working state in a folder of a project that holds a
                                             slot, one short note in any other project folder,
                                             nothing elsewhere. As plain text for Claude Code and
                                             Codex, as the JSON Antigravity (agy) or Gemini CLI
                                             reads
  shipline remind                            The daily reminder now, as a notification
  shipline snooze 2h|tomorrow|3d|off         Keeps the daily reminder quiet: for some hours, after
                                             which it shows again at the next sync (so within half
                                             an hour of the time asked); until tomorrow; or for up
                                             to two weeks
  shipline snooze note 1d|1w|off [PATH]      Stops the session note in a folder that is not your
                                             slot's project, for a day or a week
  shipline extract [--dry-run] [--all] [--with claude|codex] [SLUG …]
                                             Looks for work that was deferred, half-built, mocked or
                                             left open in each project's docs, memory files and the
                                             session transcripts of Claude Code, Codex, Antigravity
                                             and Gemini CLI, checks it
                                             against the code, and proposes what is still pending to
                                             the project's inbox
  shipline where [PATH]                      Which project a folder belongs to, as JSON
  shipline add TEXT                          Puts the text, word for word, on the backlog of the
                                             project the folder you are in belongs to
  shipline project [TITLE]                   Adds the folder you are in as a project: in the queue,
                                             not yet pulsed
  shipline plan [SLUG]                       The plan brief of the folder's project (or SLUG), to
                                             paste into an agent; shipline plan | pbcopy copies it
  shipline drift [--days N]                  One sentence on where your commits went
  shipline config remind-at HH:MM|off        When the daily reminder fires
  shipline config extract on|off             Whether extract runs on Mondays and Thursdays at 10:30
  shipline config extract-with claude|codex|auto
                                             The agent that reads for extract: auto is Claude Code
                                             when it is installed, and Codex only when it is not
  shipline config handoff-reminder on|off    Whether Claude Code says once per session, when it
                                             stops, that commits landed in the project of a slot
                                             and no handoff was written today (shipline hook stop,
                                             which the plugin runs). Off until switched on
  shipline setup codex [--remove] [--skills DIR]
                                             Connects Codex: adds the session hook to
                                             ~/.codex/hooks.json, Shipline's MCP server to
                                             ~/.codex/config.toml (signed in through shipline
                                             mcp-headers, so no token is written there), a note in
                                             ~/.codex/AGENTS.md naming the skills, and links the
                                             skills into ~/.agents/skills
  shipline setup gemini [--remove] [--skills DIR]
                                             Connects Gemini CLI: adds the session hook and
                                             Shipline's MCP server (as shipline mcp) to
                                             ~/.gemini/settings.json, and links the skills into
                                             ~/.agents/skills
  shipline mcp                               Shipline's MCP server over stdin and stdout, for an agent
                                             that starts one as a command (Antigravity, Gemini CLI):
                                             passes each message to the instance, signed in as this
                                             machine is
  shipline doctor [claude|codex|agy|gemini]  Says how this computer is connected: the sign-in, the
                                             roots, the cache, and each coding agent's hook, MCP
                                             server and skills, with the fix for what is missing.
                                             Changes nothing
  shipline version                           The version of the binary
  shipline mcp-headers                       Prints the sign-in header for Shipline's MCP server as
                                             JSON, for Claude Code's headersHelper
  shipline service install|uninstall         The background service: runs sync every half hour and
                                             the reminder daily
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "login":
		err = cmdLogin(ctx, args[1:], stderr)
	case "roots":
		err = cmdRoots(args[1:], stdout)
	case "sync":
		err = cmdSync(ctx, args[1:], stdout)
	case "status":
		err = cmdStatus(ctx, stdout)
	case "scan":
		err = cmdScan(ctx, args[1:], stdout)
	case "ops":
		err = cmdOps(ctx, stdout)
	case "op":
		err = cmdOp(ctx, args[1:], stdout)
	case "hook":
		// A hook must never break a session: it always exits 0.
		cmdHook(args[1:], stdin, stdout)
		return 0
	case "where":
		err = cmdWhere(args[1:], stdout)
	case "add":
		err = cmdAdd(ctx, args[1:], stdout)
	case "project":
		err = cmdProject(ctx, args[1:], stdout)
	case "plan":
		err = cmdPlan(ctx, args[1:], stdout)
	case "mcp-headers":
		err = cmdMcpHeaders(stdout)
	case "mcp":
		err = cmdMcp(ctx, stdin, stdout)
	case "doctor":
		err = cmdDoctor(ctx, args[1:], stdout)
	case "drift":
		err = cmdDrift(ctx, args[1:], stdout)
	case "remind":
		err = cmdRemind(ctx)
	case "snooze":
		err = cmdSnooze(ctx, args[1:], stdout)
	case "extract":
		err = cmdExtract(ctx, args[1:], stdout)
	case "setup":
		err = cmdSetup(args[1:], stdout)
	case "service":
		err = cmdService(args[1:], stdout)
	case "config":
		err = cmdConfig(args[1:], stdout)
	case "version", "--version":
		info, ok := debug.ReadBuildInfo()
		fmt.Fprintln(stdout, versionOf(version, info, ok))
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
	default:
		fmt.Fprintf(stderr, "shipline: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "shipline:", err)
		return 1
	}
	return 0
}

func client(cfg config.Config) (*api.Client, error) {
	if cfg.Token == "" {
		return nil, errors.New("not signed in: run `shipline login`")
	}
	return api.New(cfg.URL, cfg.Token), nil
}

func cmdLogin(ctx context.Context, args []string, stderr io.Writer) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	flags := flag.NewFlagSet("login", flag.ContinueOnError)
	url := flags.String("url", cfg.URL, "the Shipline instance")
	name := flags.String("name", "Shipline CLI on "+host, "how this machine is listed under Account")
	if err := flags.Parse(args); err != nil {
		return err
	}
	anonymous := api.New(*url, "")
	var start struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		Complete   string `json:"verification_uri_complete"`
		ExpiresIn  int    `json:"expires_in"`
		Interval   int    `json:"interval"`
	}
	if err := anonymous.Do(ctx, http.MethodPost, "/api/auth/device", map[string]string{"client_name": *name}, &start); err != nil {
		return fmt.Errorf("start the sign-in: %w", err)
	}
	fmt.Fprintf(stderr, "Open %s and approve the code %s.\n", start.Complete, start.UserCode)
	openBrowser(start.Complete)

	interval := time.Duration(max(start.Interval, 1)) * time.Second
	deadline := time.Now().Add(time.Duration(start.ExpiresIn) * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
		var granted struct {
			AccessToken string `json:"access_token"`
			User        struct {
				Login string `json:"login"`
			} `json:"user"`
		}
		err := anonymous.Do(ctx, http.MethodPost, "/api/auth/token", map[string]string{"device_code": start.DeviceCode}, &granted)
		var failure *api.Error
		switch {
		case err == nil:
			cfg.URL, cfg.Token = *url, granted.AccessToken
			if err := config.Save(cfg); err != nil {
				return err
			}
			fmt.Fprintf(stderr, "Signed in as %s.\n", granted.User.Login)
			return nil
		case errors.As(err, &failure) && failure.Message == "authorization_pending":
		case errors.As(err, &failure) && failure.Message == "slow_down":
			interval += 5 * time.Second
		default:
			return fmt.Errorf("the sign-in was not approved: %w", err)
		}
	}
	return errors.New("the code expired before it was approved")
}

func openBrowser(url string) {
	opener := map[string]string{"darwin": "open", "linux": "xdg-open"}[runtime.GOOS]
	if opener == "" {
		return
	}
	// Best effort: the address is printed either way.
	_ = exec.Command(opener, url).Start()
}

func absolute(path string) (string, error) {
	expanded, err := config.ExpandHome(path)
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", path, err)
	}
	return abs, nil
}

func cmdRoots(args []string, stdout io.Writer) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		if len(cfg.Roots) == 0 {
			fmt.Fprintln(stdout, "No roots yet. Add the folder that holds your projects: shipline roots add ~/code")
		}
		for _, root := range cfg.Roots {
			fmt.Fprintln(stdout, root)
		}
		return nil
	}
	if len(args) != 2 || (args[0] != "add" && args[0] != "remove") {
		return errors.New("usage: shipline roots [add|remove PATH]")
	}
	path, err := absolute(args[1])
	if err != nil {
		return err
	}
	// A root is kept by its real path: agents report the folder they work in with its symbolic
	// links followed (/private/… on macOS), and Claude Code names its transcript folders after it.
	real := path
	if followed, err := filepath.EvalSymlinks(path); err == nil {
		real = followed
	}
	if args[0] == "add" {
		info, err := os.Stat(real)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("%s is not a folder", path)
		}
		if !slices.Contains(cfg.Roots, real) {
			cfg.Roots = append(cfg.Roots, real)
		}
	} else {
		cfg.Roots = slices.DeleteFunc(cfg.Roots, func(root string) bool { return root == path || root == real })
	}
	return config.Save(cfg)
}

type folderFacts struct {
	Folder string     `json:"folder"`
	Facts  scan.Facts `json:"facts"`
}

// scanRoots collects the facts of every project folder under the roots, a few at a time.
func scanRoots(ctx context.Context, roots []string, github bool) ([]folderFacts, error) {
	found, err := scan.Folders(roots)
	if err != nil {
		return nil, err
	}
	results := make([]folderFacts, len(found))
	limit := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, folder := range found {
		wg.Add(1)
		limit <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-limit }()
			results[i] = folderFacts{Folder: folder.Name, Facts: scan.Folder(ctx, folder.Path, github)}
		}()
	}
	wg.Wait()
	return results, ctx.Err()
}

func cmdSync(ctx context.Context, args []string, stdout io.Writer) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("sync", flag.ContinueOnError)
	github := flags.Bool("github", cfg.GitHub, "also ask the gh CLI about each repository")
	quiet := flags.Bool("quiet", false, "print nothing on success")
	if err := flags.Parse(args); err != nil {
		return err
	}
	c, err := client(cfg)
	if err != nil {
		return err
	}
	if len(cfg.Roots) == 0 {
		return errors.New("no roots yet: run `shipline roots add PATH` with the folder that holds your projects")
	}
	found, err := scanRoots(ctx, cfg.Roots, *github)
	if err != nil {
		return err
	}
	// The first sync of a computer gives it an id, kept in the config from then on.
	if cfg.Machine == "" {
		if cfg.Machine, err = config.NewMachine(); err != nil {
			return err
		}
		if err := config.Save(cfg); err != nil {
			return err
		}
	}
	known := make([]string, len(found))
	for i, item := range found {
		known[i] = item.Folder
	}
	const batch = 50
	for start := 0; start < len(found) || start == 0; start += batch {
		end := min(start+batch, len(found))
		last := end == len(found)
		input := map[string]any{"folders": found[start:end], "complete": last, "machine": cfg.Machine}
		if last {
			input["known"] = known
		}
		if err := c.Op(ctx, "facts.save", input, nil); err != nil {
			return fmt.Errorf("send the facts: %w", err)
		}
		if last {
			break
		}
	}
	st, err := fetchState(ctx, c)
	if err != nil {
		return err
	}
	if !*quiet {
		fmt.Fprintf(stdout, "Synced %d folders. %d projects, %d in a slot.\n", len(found), len(st.Projects), len(st.Ships))
	}
	return remindAgain(cfg, st)
}

// remindAgain shows the reminder once when a snooze of some hours has run out. The sync runs
// every half hour, so that is how close to the asked time it comes.
func remindAgain(cfg config.Config, st *state.State) error {
	if cfg.RemindAt == "" {
		return nil
	}
	hour, minute, err := service.ParseTime(cfg.RemindAt)
	if err != nil {
		return err
	}
	cacheDir, err := config.CacheDir()
	if err != nil {
		return err
	}
	marker := filepath.Join(cacheDir, "reminded-after-snooze")
	shown, err := os.ReadFile(marker)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", marker, err)
	}
	key, due := st.RemindAgain(time.Now(), hour, minute, strings.TrimSpace(string(shown)))
	if !due {
		return nil
	}
	if err := os.WriteFile(marker, []byte(key+"\n"), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", marker, err)
	}
	return showReminder(st)
}

// cmdSnooze keeps the daily reminder quiet for a while, or stops the session note of a folder
// that is not the slot's project. The reminder's quiet is stored in Shipline, so the Board and
// this machine agree; the note's quiet is a local file, because the hook runs without the network.
func cmdSnooze(ctx context.Context, args []string, stdout io.Writer) error {
	const use = "usage: shipline snooze 2h|tomorrow|3d|off  |  shipline snooze note 1d|1w|off [PATH]"
	now := time.Now()
	if len(args) >= 2 && len(args) <= 3 && args[0] == "note" {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		dir := "."
		if len(args) == 3 {
			dir = args[2]
		}
		if dir, err = absolute(dir); err != nil {
			return err
		}
		folder, ok := state.FolderUnder(dir, cfg.Roots)
		if !ok {
			return fmt.Errorf("%s is not inside a project folder under your roots", dir)
		}
		configDir, err := config.Dir()
		if err != nil {
			return err
		}
		notes, err := quiet.Load(configDir)
		if err != nil {
			return err
		}
		if args[1] == "off" {
			delete(notes, folder)
			if err := quiet.Save(configDir, notes, now); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "The session note is back for %s.\n", folder)
			return nil
		}
		until, err := quiet.Until(args[1], now)
		if err != nil {
			return err
		}
		notes[folder] = until
		if err := quiet.Save(configDir, notes, now); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "No session note in %s until %s. The project in a slot still shows its state.\n", folder, until.Local().Format("Mon 2 Jan 15:04"))
		return nil
	}
	if len(args) != 1 {
		return errors.New(use)
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	c, err := client(cfg)
	if err != nil {
		return err
	}
	var until any
	said := "The reminder is back to its usual time."
	if args[0] != "off" {
		moment, err := quiet.Until(args[0], now)
		if err != nil {
			return err
		}
		until = moment.Format(time.RFC3339)
		said = fmt.Sprintf("The reminder is quiet until %s.", moment.Local().Format("Mon 2 Jan 15:04"))
		if strings.HasSuffix(args[0], "h") {
			said += " It shows again at the first sync after that, so within half an hour of it."
		}
	}
	if err := c.Op(ctx, "reminder.snooze", map[string]any{"until": until}, nil); err != nil {
		return err
	}
	if err := refreshState(ctx, c); err != nil {
		return err
	}
	fmt.Fprintln(stdout, said)
	return nil
}

func cmdStatus(ctx context.Context, stdout io.Writer) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	path, _ := config.Path()
	fmt.Fprintf(stdout, "Config:    %s\nInstance:  %s\n", path, cfg.URL)
	if cfg.Token == "" {
		fmt.Fprintln(stdout, "Signed in: no (run `shipline login`)")
	} else if err := api.New(cfg.URL, cfg.Token).Do(ctx, http.MethodGet, "/api/state", nil, nil); err != nil {
		fmt.Fprintf(stdout, "Signed in: the token was refused or the instance is unreachable (%v)\n", err)
	} else {
		fmt.Fprintln(stdout, "Signed in: yes")
	}
	fmt.Fprintf(stdout, "Roots:     %d\n", len(cfg.Roots))
	for _, root := range cfg.Roots {
		fmt.Fprintf(stdout, "           %s\n", root)
	}
	reminder := "off"
	if cfg.RemindAt != "" {
		reminder = cfg.RemindAt
	}
	fmt.Fprintf(stdout, "Reminder:  %s\n", reminder)
	cacheDir, err := config.CacheDir()
	if err != nil {
		return err
	}
	st, err := state.Load(cacheDir)
	switch {
	case err != nil:
		return err
	case st == nil:
		fmt.Fprintln(stdout, "Last sync: never (run `shipline sync`)")
	default:
		fmt.Fprintf(stdout, "Last sync: %s, %d projects, %d in a slot\n", st.GeneratedAt, len(st.Projects), len(st.Ships))
	}
	return nil
}

func cmdScan(ctx context.Context, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("scan", flag.ContinueOnError)
	github := flags.Bool("github", false, "also ask the gh CLI")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return errors.New("usage: shipline scan PATH [--github]")
	}
	path, err := absolute(flags.Arg(0))
	if err != nil {
		return err
	}
	return printJSON(stdout, scan.Folder(ctx, path, *github))
}

func printJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}

func cmdOps(ctx context.Context, stdout io.Writer) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	c, err := client(cfg)
	if err != nil {
		return err
	}
	var listing struct {
		Operations []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			ReadOnly    bool   `json:"readOnly"`
		} `json:"operations"`
	}
	if err := c.Do(ctx, http.MethodGet, "/api/ops", nil, &listing); err != nil {
		return err
	}
	for _, op := range listing.Operations {
		fmt.Fprintf(stdout, "%s\n    %s\n", op.Name, op.Description)
	}
	return nil
}

func cmdOp(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) < 1 || len(args) > 2 {
		return errors.New("usage: shipline op NAME [JSON]")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	c, err := client(cfg)
	if err != nil {
		return err
	}
	var input any = map[string]any{}
	if len(args) == 2 {
		if err := json.Unmarshal([]byte(args[1]), &input); err != nil {
			return fmt.Errorf("the input is not valid JSON: %w", err)
		}
	}
	var result json.RawMessage
	if err := c.Op(ctx, args[0], input, &result); err != nil {
		return err
	}
	// A change makes the cached state out of date; the hook and the reminder read the cache.
	if !strings.HasSuffix(args[0], ".get") && args[0] != "folders.unmapped" {
		if err := refreshState(ctx, c); err != nil {
			return fmt.Errorf("the operation was done, but the local cache could not be refreshed: %w", err)
		}
	}
	if len(result) == 0 {
		return nil
	}
	var value any
	if err := json.Unmarshal(result, &value); err != nil {
		return fmt.Errorf("the result is not valid JSON: %w", err)
	}
	return printJSON(stdout, value)
}

// cmdHook prints what a session should be told, in the form its agent reads (--format: plain
// text for Claude Code and Codex, JSON for Antigravity and Gemini CLI). It reads the hook's JSON
// from stdin for the working directory, uses only the cached state, and says in one line when it
// cannot build the note.
func cmdHook(args []string, stdin io.Reader, stdout io.Writer) {
	if len(args) == 1 && args[0] == "stop" {
		// Whatever goes wrong, the end of a turn is not the place to say so.
		if reminder, err := handoffReminder(stdin); err == nil && reminder != "" {
			fmt.Fprintln(stdout, reminder)
		}
		return
	}
	if len(args) == 0 || args[0] != "session-start" {
		return
	}
	flags := flag.NewFlagSet("hook session-start", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	format := flags.String("format", hook.Claude, "the agent that reads the note: claude (also Codex), agy or gemini")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() > 0 {
		return
	}
	note, err := sessionNote(stdin)
	if err != nil {
		note = fmt.Sprintf("Shipping: the session note could not be built (%v).", err)
	}
	// An unknown format prints nothing: a hook must never break a session.
	if out, err := hook.Output(*format, note); err == nil {
		fmt.Fprint(stdout, out)
	}
}

// handoffReminder is what the Stop hook of Claude Code prints, as the JSON it reads: one message
// to the owner, once per session, when the owner switched the reminder on, the session's folder
// belongs to a project in a slot, commits landed there in the last day, and the last handoff
// was not written today. It is empty in every other case. Nothing leaves the machine: it reads
// the config, the cached state and the folder's own git history.
func handoffReminder(stdin io.Reader) (string, error) {
	cfg, err := config.Load()
	if err != nil || !cfg.HandoffReminder {
		return "", err
	}
	payload, err := hook.Read(stdin)
	if err != nil {
		return "", err
	}
	dir := payload.Dir()
	if dir == "" {
		if dir, err = os.Getwd(); err != nil {
			return "", err
		}
	}
	cacheDir, err := config.CacheDir()
	if err != nil {
		return "", err
	}
	st, err := state.Load(cacheDir)
	if err != nil || st == nil {
		return "", err
	}
	folder, ok := state.FolderUnder(dir, cfg.Roots)
	if !ok {
		return "", nil
	}
	now := time.Now()
	title, due := st.HandoffDue(folder, now.Local().Format(time.DateOnly))
	if !due {
		return "", nil
	}
	// The repository the session worked in: the folder itself, or the one a worktree was made from.
	repo := dir
	if main := scan.MainWorktree(dir); main != "" {
		repo = main
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if scan.CommitsSince(ctx, repo, 1) == 0 || !quiet.First(cacheDir, payload.Session(), "handoff", now) {
		return "", nil
	}
	message, err := json.Marshal(map[string]string{
		"systemMessage": fmt.Sprintf("Shipline: commits landed in %s today and no handoff is written yet. /shipline-handoff records what changed.", title),
	})
	return string(message), err
}

func sessionNote(stdin io.Reader) (string, error) {
	payload, err := hook.Read(stdin)
	if err != nil {
		return "", err
	}
	dir := payload.Dir()
	if dir == "" {
		if dir, err = os.Getwd(); err != nil {
			return "", fmt.Errorf("find the working directory: %w", err)
		}
	}
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}
	cacheDir, err := config.CacheDir()
	if err != nil {
		return "", err
	}
	st, err := state.Load(cacheDir)
	if err != nil || st == nil {
		return "", err
	}
	// Outside every root there is nothing to say.
	folder, ok := state.FolderUnder(dir, cfg.Roots)
	if !ok {
		return "", nil
	}
	now := time.Now()
	// The owner may have asked for silence in a folder that is not their slot's project. The
	// working state of the project in a slot is never silenced.
	if project := st.ProjectFor(folder); project == nil || project.Status != "active" {
		configDir, err := config.Dir()
		if err != nil {
			return "", err
		}
		notes, err := quiet.Load(configDir)
		if err != nil {
			return "", err
		}
		if notes.Quiet(folder, now) {
			return "", nil
		}
	}
	note := st.Note(folder, now)
	// The hook can be registered twice for one session; only the first says the note.
	if note != "" && !quiet.Once(cacheDir, payload.Session(), now) {
		return "", nil
	}
	return note, nil
}

func osascript(script []string, argv ...string) error {
	out, err := exec.Command("/usr/bin/osascript", append(script, argv...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s", string(out))
	}
	return nil
}

func notify(title, body string) error {
	switch runtime.GOOS {
	case "darwin":
		return osascript([]string{"-e", "on run argv", "-e", "display notification (item 2 of argv) with title (item 1 of argv)", "-e", "end run"}, title, body)
	case "linux":
		out, err := exec.Command("notify-send", title, body).CombinedOutput()
		if err != nil {
			return fmt.Errorf("notify-send: %s", string(out))
		}
		return nil
	default:
		return fmt.Errorf("no notification support on %s", runtime.GOOS)
	}
}

func cmdRemind(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	cacheDir, err := config.CacheDir()
	if err != nil {
		return err
	}
	// Prefer a fresh answer; fall back to the cache when the network is down.
	st, loadErr := state.Load(cacheDir)
	if cfg.Token != "" {
		var fresh state.State
		if err := api.New(cfg.URL, cfg.Token).Do(ctx, http.MethodGet, "/api/state", nil, &fresh); err == nil {
			st = &fresh
			loadErr = state.Save(cacheDir, &fresh)
		}
	}
	if st == nil {
		reason := "nothing has been synced yet"
		if loadErr != nil {
			reason = loadErr.Error()
		}
		// Nobody reads the log, so a broken reminder shows itself where the reminder would have.
		_ = notify("Shipline", "The reminder could not be built: "+reason)
		return fmt.Errorf("build the reminder: %s", reason)
	}
	// The owner asked for quiet: say nothing. If the quiet ends later today, the next sync shows it.
	if st.RemindQuiet(time.Now()) {
		return nil
	}
	return showReminder(st)
}

// showReminder shows the reminder as a notification. A project the owner set aside is left out;
// when that leaves nothing, it says nothing. Mail is not sent from here: an account that wants the
// reminder by mail switches it on under Account, and the site sends it.
func showReminder(st *state.State) error {
	headline, ok := st.Reminder(time.Now())
	if !ok {
		return nil
	}
	if err := notify("Shipline", headline); err != nil {
		return fmt.Errorf("notification: %w", err)
	}
	return nil
}

// serviceBinary is the path the background service runs. When the shipline on the PATH is this
// program, it is that path: a package manager keeps it across upgrades, while the file behind it
// moves (Homebrew links bin/shipline into a folder named after the version, and removes the
// folder at the next upgrade). Otherwise it is this program's own file.
func serviceBinary(executable string, look func(string) (string, error)) string {
	own := executable
	if resolved, err := filepath.EvalSymlinks(executable); err == nil {
		own = resolved
	}
	onPath, err := look("shipline")
	if err != nil {
		return own
	}
	if target, err := filepath.EvalSymlinks(onPath); err != nil || target != own {
		return own
	}
	if abs, err := filepath.Abs(onPath); err == nil {
		return abs
	}
	return own
}

func cmdService(args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: shipline service install|uninstall")
	}
	switch args[0] {
	case "install":
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		executable, err := os.Executable()
		if err != nil {
			return fmt.Errorf("find this program: %w", err)
		}
		written, err := service.Install(serviceBinary(executable, exec.LookPath), cfg.RemindAt, cfg.Extract)
		for _, path := range written {
			fmt.Fprintln(stdout, "installed", path)
		}
		return err
	case "uninstall":
		removed, err := service.Uninstall()
		for _, path := range removed {
			fmt.Fprintln(stdout, "removed", path)
		}
		return err
	default:
		return errors.New("usage: shipline service install|uninstall")
	}
}

// cmdSetup connects an agent that takes no plugin of Shipline's: the session note through the
// agent's own hooks, the MCP server through its config, and the skills where it looks for them.
// Each file is merged into, never replaced, and --remove takes out what was added. Antigravity
// needs none of this: it installs the plugin (agy plugin install).
func cmdSetup(args []string, stdout io.Writer) error {
	const use = "usage: shipline setup codex|gemini [--remove] [--skills DIR]"
	if len(args) == 0 || (args[0] != "codex" && args[0] != "gemini") {
		return errors.New(use)
	}
	agent := args[0]
	flags := flag.NewFlagSet("setup "+agent, flag.ContinueOnError)
	remove := flags.Bool("remove", false, "take out what setup added")
	skills := flags.String("skills", "", "the folder that holds the Shipline skills (skills in a copy of the plugin)")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() > 0 {
		return errors.New(use)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find the home directory: %w", err)
	}
	// Where the agent keeps its settings, and what it is called.
	agentHome, name := filepath.Join(home, ".gemini"), "Gemini CLI"
	if agent == "codex" {
		name = "Codex"
		if agentHome = os.Getenv("CODEX_HOME"); agentHome == "" {
			agentHome = filepath.Join(home, ".codex")
		}
	}
	if info, err := os.Stat(agentHome); err != nil || !info.IsDir() {
		return fmt.Errorf("the folder of %s was not found at %s: install %s and start it once first", name, agentHome, name)
	}
	say := func(report []string) {
		for _, line := range report {
			fmt.Fprintln(stdout, line)
		}
	}
	if *remove {
		uninstall := agentsetup.UninstallGemini
		if agent == "codex" {
			uninstall = agentsetup.Uninstall
		}
		report, err := uninstall(agentHome)
		if err != nil {
			return err
		}
		say(report)
		fmt.Fprintln(stdout, "The skills in ~/.agents/skills were left: other agents read them too.")
		return nil
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	// Where the skills are is found before anything is written: a setup that cannot finish
	// changes nothing.
	from := *skills
	if from == "" {
		path, err := extract.SkillPath(home)
		if err != nil {
			return err
		}
		if path, err = filepath.EvalSymlinks(path); err != nil {
			return fmt.Errorf("find the skills: %w", err)
		}
		from = filepath.Dir(filepath.Dir(path))
	}
	if from, err = filepath.Abs(from); err != nil {
		return fmt.Errorf("find the skills: %w", err)
	}
	to := filepath.Join(home, ".agents", "skills")
	// The skills folder may itself be the plugin's: then there is nothing to link.
	if resolved, _ := filepath.EvalSymlinks(to); resolved == from {
		to = ""
	}
	var report []string
	if agent == "codex" {
		report, err = agentsetup.Install(agentHome, cfg.URL, from, to)
	} else {
		report, err = agentsetup.InstallGemini(agentHome, from, to)
	}
	if err != nil {
		return err
	}
	say(report)
	if agent == "codex" {
		fmt.Fprint(stdout, "\nOne step is yours: Codex runs a new hook only after you trust it. Start codex, type /hooks, and trust the Shipline entry.\nCodex's commands cannot reach the network unless you let them, so in Codex the skills use the MCP tools.\n")
	} else {
		fmt.Fprint(stdout, "\nGemini CLI starts Shipline's MCP server as `shipline mcp`, signed in as this machine is. Run /hooks in gemini to see the session hook.\n")
	}
	return nil
}

func cmdConfig(args []string, stdout io.Writer) error {
	if len(args) != 2 {
		return errors.New("usage: shipline config remind-at HH:MM|off | extract on|off | extract-with claude|codex|auto | handoff-reminder on|off")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	value := args[1]
	if value == "off" {
		value = ""
	}
	switch args[0] {
	case "remind-at":
		if value != "" {
			if _, _, err := service.ParseTime(value); err != nil {
				return err
			}
		}
		cfg.RemindAt = value
	case "extract":
		if args[1] != "on" && args[1] != "off" {
			return errors.New("usage: shipline config extract on|off")
		}
		cfg.Extract = args[1] == "on"
	case "handoff-reminder":
		if args[1] != "on" && args[1] != "off" {
			return errors.New("usage: shipline config handoff-reminder on|off")
		}
		cfg.HandoffReminder = args[1] == "on"
	case "extract-with":
		switch args[1] {
		case "auto":
			cfg.ExtractWith = ""
		case string(extract.Claude), string(extract.Codex):
			cfg.ExtractWith = args[1]
		default:
			return errors.New("usage: shipline config extract-with claude|codex|auto")
		}
	default:
		return fmt.Errorf("unknown setting %q: use remind-at, extract, extract-with or handoff-reminder", args[0])
	}
	if err := config.Save(cfg); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Saved. Run `shipline service install` again for a schedule change to take effect.")
	return nil
}

// changedSince says whether anything happened in a project since it was last looked through:
// a commit in one of its folders, a moved HEAD, or a transcript written.
func changedSince(ctx context.Context, job extract.Job, last extract.LogEntry) bool {
	if extract.Newest(job.Transcripts, job.Files()).After(last.At) {
		return true
	}
	days := int(time.Since(last.At).Hours()/24) + 1
	for _, folder := range job.Folders {
		if prev := last.HeadSHAs[folder]; prev != "" {
			if head := scan.HeadSHA(ctx, folder); head != "" && head != prev {
				return true
			}
		}
		if scan.CommitsSince(ctx, folder, days) > 0 {
			return true
		}
	}
	return false
}

// cmdExtract looks through the projects on this machine for open work. An agent does the
// reading here, Claude Code or Codex, following the shipline-extract skill; only the items it finds
// go to Shipline.
func cmdExtract(ctx context.Context, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("extract", flag.ContinueOnError)
	dryRun := flags.Bool("dry-run", false, "print what would be proposed and send nothing")
	all := flags.Bool("all", false, "also read projects nothing happened in since the last pass")
	with := flags.String("with", "", "the agent that reads: claude or codex (default: the configured one)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	wanted := flags.Args()
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	c, err := client(cfg)
	if err != nil {
		return err
	}
	st, err := fetchState(ctx, c)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find the home directory: %w", err)
	}
	wantedRunner := *with
	if wantedRunner == "" {
		wantedRunner = cfg.ExtractWith
	}
	runner, agent, err := extract.Choose(wantedRunner, home, exec.LookPath)
	if err != nil {
		return err
	}
	// Said every time: the agent decides whose model reads the docs and transcripts.
	fmt.Fprintf(stdout, "Reading with %s (%s).\n", map[extract.Runner]string{extract.Claude: "Claude Code", extract.Codex: "Codex"}[runner], agent)
	skill, err := extract.FindSkill(home)
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find this program: %w", err)
	}
	cacheDir, err := config.CacheDir()
	if err != nil {
		return err
	}
	log, err := extract.LoadLog(cacheDir)
	if err != nil {
		return err
	}

	found, err := scan.Folders(cfg.Roots)
	if err != nil {
		return err
	}
	paths := map[string]string{}
	var everyFolder []string
	for _, folder := range found {
		paths[folder.Name] = folder.Path
		everyFolder = append(everyFolder, folder.Path)
	}
	transcriptRoot := filepath.Join(home, ".claude", "projects")
	var entries []string
	if listed, err := os.ReadDir(transcriptRoot); err == nil {
		for _, entry := range listed {
			if entry.IsDir() {
				entries = append(entries, entry.Name())
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", transcriptRoot, err)
	}

	sessions, compressed, err := extract.CodexSessions(filepath.Join(home, ".codex", "sessions"), everyFolder)
	if err != nil {
		return err
	}
	if compressed > 0 {
		fmt.Fprintf(stdout, "%d older Codex sessions are compressed (.zst) and were not looked at.\n", compressed)
	}
	// Antigravity and Gemini CLI both keep their sessions under ~/.gemini.
	geminiHome := filepath.Join(home, ".gemini")
	antigravity, skipped, err := extract.AntigravityTranscripts(ctx, geminiHome, everyFolder)
	if err != nil {
		return err
	}
	if skipped != "" {
		fmt.Fprintln(stdout, skipped)
	}
	gemini, err := extract.GeminiSessions(geminiHome, everyFolder)
	if err != nil {
		return err
	}

	for _, slug := range wanted {
		if !slices.ContainsFunc(st.Projects, func(p state.Project) bool { return p.Slug == slug }) {
			return fmt.Errorf("there is no project called %s", slug)
		}
	}
	var failures []error
	for _, project := range st.Projects {
		named := slices.Contains(wanted, project.Slug)
		if len(wanted) > 0 && !named {
			continue
		}
		// A project that is finished, set down or archived is left alone unless it is asked for.
		if !named && (project.Status == "done" || project.Status == "frozen" || project.Status == "compost") {
			continue
		}
		job := extract.Job{Slug: project.Slug, Title: project.Title}
		for _, name := range project.Folders {
			if path, here := paths[name]; here {
				job.Folders = append(job.Folders, path)
			}
		}
		if len(job.Folders) == 0 {
			if named {
				fmt.Fprintf(stdout, "%s: none of its folders is on this machine.\n", project.Title)
			}
			continue
		}
		for _, entry := range extract.TranscriptDirs(entries, everyFolder, job.Folders) {
			job.Transcripts = append(job.Transcripts, filepath.Join(transcriptRoot, entry))
		}
		job.Sessions = extract.SessionsOf(sessions, job.Folders)
		job.Antigravity = extract.Of(antigravity, job.Folders)
		job.Gemini = extract.Of(gemini, job.Folders)
		last := log[project.Slug]
		if !named && !*all && !last.At.IsZero() && !changedSince(ctx, job, last) {
			fmt.Fprintf(stdout, "%s: nothing new since %s, skipped.\n", project.Title, last.At.Format("2006-01-02"))
			continue
		}
		if !*all && !last.At.IsZero() {
			job.Cutoff = last.At
			job.Sessions = extract.SessionsSince(job.Sessions, last.At)
			job.Antigravity = extract.SessionsSince(job.Antigravity, last.At)
			job.Gemini = extract.SessionsSince(job.Gemini, last.At)
			changed := map[string][]string{}
			for _, folder := range job.Folders {
				if prev := last.HeadSHAs[folder]; prev != "" {
					if files := scan.ChangedFilesSince(ctx, folder, prev); len(files) > 0 {
						changed[folder] = files
					}
				}
			}
			if len(changed) > 0 {
				job.ChangedFiles = changed
			}
		}
		// A computer that never looked through this project goes on from where another of the
		// owner's computers left off, as far as the files go. Its own sessions were read nowhere.
		if !*all && last.At.IsZero() {
			var cursors []extract.Cursor
			if err := c.Op(ctx, "extract.cursors", map[string]string{"slug": project.Slug}, &cursors); err != nil {
				fmt.Fprintf(stdout, "%s: where another computer left off could not be read (%v), so it is read in full.\n", project.Title, err)
			}
			heads := map[string]string{}
			for _, folder := range job.Folders {
				heads[folder] = scan.HeadSHA(ctx, folder)
			}
			at, files, unchanged, ok := extract.Elsewhere(cursors, project.Folders, paths, heads, func(folder, sha string) []string {
				if !scan.HasCommit(ctx, folder, sha) {
					return nil
				}
				return append([]string{}, scan.ChangedFilesSince(ctx, folder, sha)...)
			})
			if ok {
				job.Elsewhere, job.ChangedFiles, job.Unchanged = at, files, unchanged
				nothingHere := len(job.Transcripts) == 0 && len(job.Files()) == 0
				if !named && nothingHere && len(unchanged) == len(job.Folders) {
					fmt.Fprintf(stdout, "%s: read on another computer on %s and unchanged since, skipped.\n", project.Title, at.Local().Format("2006-01-02"))
					// From here on this computer has its own record of the project.
					log[project.Slug] = extract.LogEntry{At: time.Now(), HeadSHAs: heads}
					if err := extract.SaveLog(cacheDir, log); err != nil {
						return err
					}
					continue
				}
			}
		}

		fmt.Fprintf(stdout, "== %s\n", project.Title)
		runCtx, cancel := context.WithTimeout(ctx, 20*time.Minute)
		// The session calls `shipline op …`, and its hooks call tools like node; a service has a
		// PATH with neither, so the usual places are added behind what is already there.
		places := []string{filepath.Dir(self), os.Getenv("PATH"), filepath.Join(home, ".local", "bin"), filepath.Join(home, ".local", "share", "mise", "shims"), "/opt/homebrew/bin", "/usr/local/bin"}
		env := append(os.Environ(), "PATH="+strings.Join(places, string(os.PathListSeparator)))
		var runErr error
		var final extract.Step
		if runner == extract.Codex {
			fmt.Fprintln(stdout, "Codex is reading; a project takes a few minutes.")
			final, runErr = extractWithCodex(runCtx, c, agent, job, skill, *dryRun, env, stdout)
		} else {
			cmd := exec.CommandContext(runCtx, agent, extract.Args(job, skill, *dryRun)...)
			cmd.Dir = job.Folders[0]
			cmd.Env = env
			final, runErr = watchSession(cmd, extract.ClaudeStep, stdout)
			if final.Final != "" {
				fmt.Fprintln(stdout, final.Final)
			}
			if runErr == nil && final.Failed {
				runErr = errors.New("the session ended in an error")
			}
		}
		// The same for every agent. final.Line is the last step it showed: empty when it never
		// took one.
		stopped := final.Limit || (runErr != nil && final.Line == "")
		cancel()
		if runErr != nil {
			failures = append(failures, fmt.Errorf("%s: %w", project.Slug, runErr))
			// No further session can do better: the account's limit is reached, or the session
			// failed before it took a single step (not signed in, no network). The projects not
			// read are not marked, so the next run takes them.
			if stopped {
				fmt.Fprintln(stdout, "Stopped here: the agent cannot start another session right now. The projects not read are taken by the next run.")
				break
			}
			continue
		}
		if !*dryRun {
			heads := map[string]string{}
			for _, folder := range job.Folders {
				if sha := scan.HeadSHA(ctx, folder); sha != "" {
					heads[folder] = sha
				}
			}
			log[project.Slug] = extract.LogEntry{At: time.Now(), HeadSHAs: heads}
			if err := extract.SaveLog(cacheDir, log); err != nil {
				return err
			}
			// Said to Shipline too, by the folders' names, so another computer need not read
			// the same files again. A pass that cannot be recorded there still counts here.
			type mark struct {
				Folder string  `json:"folder"`
				SHA    *string `json:"sha"`
			}
			var marks []mark
			for _, name := range project.Folders {
				if path, here := paths[name]; here {
					entry := mark{Folder: name}
					if sha, known := heads[path]; known {
						entry.SHA = &sha
					}
					marks = append(marks, entry)
				}
			}
			if err := c.Op(ctx, "extract.mark", map[string]any{"slug": project.Slug, "folders": marks}, nil); err != nil {
				fmt.Fprintf(stdout, "%s: this pass could not be recorded for your other computers (%v).\n", project.Title, err)
			}
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.Join(failures...)
}

// watchSession runs an agent's session and shows what it does while it does it: every line the
// agent prints is read by step, and what step makes of it is printed at once. It returns the
// last step that carried a closing message or a count of what was used, after printing the
// count. What the agent writes to stderr is kept and shown only when the session fails.
func watchSession(cmd *exec.Cmd, step func([]byte) extract.Step, stdout io.Writer) (extract.Step, error) {
	var closing extract.Step
	var complaints bytes.Buffer
	cmd.Stderr = &complaints
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return closing, fmt.Errorf("read the session's output: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return closing, err
	}
	lines := bufio.NewScanner(pipe)
	// A line can hold a whole file the session read.
	lines.Buffer(make([]byte, 0, 64*1024), 64<<20)
	for lines.Scan() {
		read := step(lines.Bytes())
		if read.Line != "" {
			for _, line := range strings.Split(read.Line, "\n") {
				fmt.Fprintf(stdout, "  · %s\n", line)
			}
		}
		if read.Line != "" {
			closing.Line = read.Line
		}
		if read.Final != "" || read.Failed {
			closing.Final, closing.Failed = read.Final, read.Failed
		}
		if read.Limit {
			closing.Limit = true
		}
		if read.Used != "" {
			closing.Used = read.Used
		}
	}
	if err := lines.Err(); err != nil {
		// A line too long to read ends the scan; the rest is drained so the session can finish.
		fmt.Fprintf(stdout, "  · (some steps could not be shown: %v)\n", err)
		_, _ = io.Copy(io.Discard, pipe)
	}
	if err := cmd.Wait(); err != nil {
		tail := complaints.Bytes()
		if len(tail) > 4000 {
			tail = tail[len(tail)-4000:]
		}
		return closing, fmt.Errorf("%w\n%s", err, tail)
	}
	if closing.Used != "" {
		fmt.Fprintf(stdout, "  Used: %s.\n", closing.Used)
	}
	return closing, nil
}

// extractWithCodex runs one job in Codex. Codex's sandbox lets the session read and keeps it
// from the network, so this program does both ends: it fetches what the project already knows
// and hands it over in the prompt, and it sends the findings the session ends with. The step it
// returns is what the session last showed and how it ended, for the caller to tell a project
// that failed from an agent that cannot go on.
func extractWithCodex(ctx context.Context, c *api.Client, codex string, job extract.Job, skill string, dryRun bool, env []string, stdout io.Writer) (extract.Step, error) {
	var final extract.Step
	var known json.RawMessage
	if err := c.Op(ctx, "items.known", map[string]string{"slug": job.Slug}, &known); err != nil {
		return final, err
	}
	dir, err := os.MkdirTemp("", "shipline-extract-")
	if err != nil {
		return final, fmt.Errorf("make a folder for the session's answer: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	schema, out := filepath.Join(dir, "schema.json"), filepath.Join(dir, "findings.json")
	if err := os.WriteFile(schema, []byte(extract.Schema), 0o600); err != nil {
		return final, fmt.Errorf("write the answer's schema: %w", err)
	}
	cmd := exec.CommandContext(ctx, codex, extract.CodexArgs(job, extract.CodexPrompt(job, skill, string(known)), schema, out)...)
	cmd.Env = env
	final, err = watchSession(cmd, extract.CodexStep, stdout)
	if final.Failed && final.Final != "" {
		fmt.Fprintln(stdout, final.Final)
	}
	if err != nil {
		return final, fmt.Errorf("codex: %w", err)
	}
	if final.Failed {
		return final, errors.New("codex: the session ended in an error")
	}
	data, err := os.ReadFile(out)
	if err != nil {
		return final, fmt.Errorf("read the session's answer: %w", err)
	}
	findings, dropped, err := extract.ParseFindings(data)
	if err != nil {
		return final, err
	}
	if findings.Report != "" {
		fmt.Fprintln(stdout, findings.Report)
	}
	if dropped > 0 {
		fmt.Fprintf(stdout, "%d findings were left out: over the limit of an item, or not in its shape.\n", dropped)
	}
	if dryRun {
		for _, item := range findings.Items {
			fmt.Fprintf(stdout, "would propose [%s] %s (%s)\n", item.Kind, item.Text, item.Source)
		}
		return final, nil
	}
	if len(findings.Items) == 0 {
		fmt.Fprintln(stdout, "Nothing to propose.")
		return final, nil
	}
	var result struct {
		Added   []string `json:"added"`
		Skipped []string `json:"skipped"`
	}
	input := map[string]any{"slug": job.Slug, "items": findings.Items}
	if err := c.Op(ctx, "inbox.propose", input, &result); err != nil {
		return final, err
	}
	fmt.Fprintf(stdout, "Added %d to the inbox; %d were already known.\n", len(result.Added), len(result.Skipped))
	return final, refreshState(ctx, c)
}

// fetchState asks the instance for the current state and writes it to the cache.
func fetchState(ctx context.Context, c *api.Client) (*state.State, error) {
	var st state.State
	if err := c.Do(ctx, http.MethodGet, "/api/state", nil, &st); err != nil {
		return nil, fmt.Errorf("fetch the state: %w", err)
	}
	cacheDir, err := config.CacheDir()
	if err != nil {
		return nil, err
	}
	if err := state.Save(cacheDir, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func refreshState(ctx context.Context, c *api.Client) error {
	_, err := fetchState(ctx, c)
	return err
}

func cmdDrift(ctx context.Context, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("drift", flag.ContinueOnError)
	days := flags.Int("days", 1, "how many days back to count")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *days < 1 {
		return errors.New("--days must be at least 1")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	cacheDir, err := config.CacheDir()
	if err != nil {
		return err
	}
	st, err := state.Load(cacheDir)
	if err != nil {
		return err
	}
	if st == nil {
		return errors.New("nothing has been synced yet: run `shipline sync`")
	}
	found, err := scan.Folders(cfg.Roots)
	if err != nil {
		return err
	}
	var counts []state.FolderCommits
	for _, folder := range found {
		counts = append(counts, state.FolderCommits{Folder: folder.Name, Commits: scan.CommitsSince(ctx, folder.Path, *days)})
	}
	fmt.Fprintln(stdout, st.Drift(counts, *days))
	return nil
}

// cmdMcpHeaders prints the header that signs an MCP client in to Shipline's MCP server, in the
// shape Claude Code's `headersHelper` reads. The token stays in the sidecar's own config file,
// so no MCP configuration has to hold it.
// cmdDoctor says how this computer is connected to Shipline: the CLI itself, then each coding
// agent, or the one named. It changes nothing, and fails when something is not as it should be,
// so a script can tell.
func cmdDoctor(ctx context.Context, args []string, stdout io.Writer) error {
	agents := doctor.Agents
	if len(args) == 1 && slices.Contains(doctor.Agents, args[0]) {
		agents = args
	} else if len(args) > 0 {
		return fmt.Errorf("usage: shipline doctor [%s]", strings.Join(doctor.Agents, "|"))
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	cacheDir, err := config.CacheDir()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find the home directory: %w", err)
	}
	dir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("find the working directory: %w", err)
	}
	reach := func() error {
		return api.New(cfg.URL, cfg.Token).Do(ctx, http.MethodGet, "/api/state", nil, nil)
	}
	sections := []doctor.Section{doctor.CLI(cfg, cacheDir, dir, time.Now(), reach)}
	for _, agent := range agents {
		sections = append(sections, doctor.Agent(agent, home))
	}
	problems := 0
	for _, section := range sections {
		fmt.Fprintf(stdout, "%s\n", section.Title)
		for _, finding := range section.Findings {
			mark := "ok"
			if !finding.OK {
				mark = "!!"
				problems++
			}
			fmt.Fprintf(stdout, "  %s  %s\n", mark, finding.Text)
			if finding.Fix != "" {
				fmt.Fprintf(stdout, "      Fix: %s\n", finding.Fix)
			}
		}
	}
	if problems > 0 {
		return fmt.Errorf("%d things need attention", problems)
	}
	return nil
}

// cmdMcp is Shipline's MCP server for an agent that starts one as a command (Antigravity, Gemini
// CLI): it passes each message on to the instance's MCP endpoint with this machine's sign-in.
func cmdMcp(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.Token == "" {
		return errors.New("not signed in: run `shipline login`")
	}
	// No overall timeout: a tool call takes as long as it takes.
	return mcpbridge.Serve(ctx, &http.Client{}, strings.TrimRight(cfg.URL, "/")+"/mcp", cfg.Token, stdin, stdout)
}

func cmdMcpHeaders(stdout io.Writer) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.Token == "" {
		return errors.New("not signed in: run `shipline login`")
	}
	return json.NewEncoder(stdout).Encode(map[string]string{"Authorization": "Bearer " + cfg.Token})
}

// cmdWhere prints which project a folder belongs to, from the cached state, for skills that
// act on "the project of this folder".
// cmdPlan prints the plan brief of a project in a slot as plain text, ready to paste into an
// agent: the project named, or the one the current folder belongs to.
func cmdPlan(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) > 1 {
		return errors.New("usage: shipline plan [SLUG]")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	slug := ""
	if len(args) == 1 {
		slug = args[0]
	} else {
		path, err := absolute(".")
		if err != nil {
			return err
		}
		cacheDir, err := config.CacheDir()
		if err != nil {
			return err
		}
		st, err := state.Load(cacheDir)
		if err != nil {
			return err
		}
		if st == nil {
			return errors.New("nothing has been synced yet: run `shipline sync`, or name the project: shipline plan SLUG")
		}
		folder, ok := state.FolderUnder(path, cfg.Roots)
		if !ok {
			return fmt.Errorf("%s is not inside a project folder: name the project, shipline plan SLUG", path)
		}
		project := st.ProjectFor(folder)
		if project == nil {
			return fmt.Errorf("%s belongs to no project: name the project, shipline plan SLUG", folder)
		}
		slug = project.Slug
	}
	c, err := client(cfg)
	if err != nil {
		return err
	}
	var brief struct {
		Text string `json:"text"`
	}
	input := map[string]string{"slug": slug, "day": time.Now().Format(time.DateOnly)}
	if err := c.Op(ctx, "plan.get", input, &brief); err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, brief.Text)
	return err
}

func cmdWhere(args []string, stdout io.Writer) error {
	dir := "."
	if len(args) == 1 {
		dir = args[0]
	} else if len(args) > 1 {
		return errors.New("usage: shipline where [PATH]")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	answer := struct {
		Folder  string         `json:"folder"`
		Project *state.Project `json:"project"`
	}{}
	if answer.Folder, answer.Project, err = locate(cfg, dir); err != nil {
		return err
	}
	return printJSON(stdout, answer)
}

// locate returns the project folder that dir sits in and the project the cached state says it
// belongs to: nil when the folder is no project yet. It needs no network.
func locate(cfg config.Config, dir string) (folder string, project *state.Project, err error) {
	path, err := absolute(dir)
	if err != nil {
		return "", nil, err
	}
	cacheDir, err := config.CacheDir()
	if err != nil {
		return "", nil, err
	}
	st, err := state.Load(cacheDir)
	if err != nil {
		return "", nil, err
	}
	if st == nil {
		return "", nil, errors.New("nothing has been synced yet: run `shipline sync`")
	}
	folder, ok := state.FolderUnder(path, cfg.Roots)
	if !ok {
		return "", nil, fmt.Errorf("%s is not inside a project folder of the configured roots", path)
	}
	return folder, st.ProjectFor(folder), nil
}

// change runs one operation that changes the account and refreshes the cached state, which the
// hook and the reminder read.
func change(ctx context.Context, cfg config.Config, name string, input any) error {
	c, err := client(cfg)
	if err != nil {
		return err
	}
	if err := c.Op(ctx, name, input, nil); err != nil {
		return err
	}
	if err := refreshState(ctx, c); err != nil {
		return fmt.Errorf("the operation was done, but the local cache could not be refreshed: %w", err)
	}
	return nil
}

// cmdAdd puts a task on the backlog of the project the current folder belongs to. It is what the
// shipline-add skill does in a session.
func cmdAdd(ctx context.Context, args []string, stdout io.Writer) error {
	text := strings.TrimSpace(strings.Join(args, " "))
	if text == "" || strings.HasPrefix(text, "-") {
		return errors.New("usage: shipline add TEXT")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	folder, project, err := locate(cfg, ".")
	if err != nil {
		return err
	}
	if project == nil {
		return fmt.Errorf("%s is not a project in Shipline yet: `shipline project` adds it", folder)
	}
	input := map[string]string{"slug": project.Slug, "lane": "backlog", "text": text}
	if err := change(ctx, cfg, "item.add", input); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "Added to the backlog of %s: %s\n", project.Title, text)
	return err
}

// cmdProject adds the current folder as a project, titled as given or after the folder. It is
// what the shipline-project skill does in a session.
func cmdProject(ctx context.Context, args []string, stdout io.Writer) error {
	title := strings.TrimSpace(strings.Join(args, " "))
	if strings.HasPrefix(title, "-") {
		return errors.New("usage: shipline project [TITLE]")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	folder, project, err := locate(cfg, ".")
	if err != nil {
		return err
	}
	if project != nil {
		return fmt.Errorf("%s already belongs to %s, which is marked %s in Shipline", folder, project.Title, project.Status)
	}
	if title == "" {
		title = filepath.Base(folder)
	}
	input := struct {
		Title   string   `json:"title"`
		Folders []string `json:"folders"`
	}{title, []string{folder}}
	if err := change(ctx, cfg, "project.add", input); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "Added %s to Shipline as %s: in the queue, not yet pulsed.\n", folder, title)
	return err
}
