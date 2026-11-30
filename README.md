# Shipline CLI

The half of [Shipline](https://ship.entro314.com) that runs on your computer: one Go binary with
no dependencies beyond the standard library. It scans the project folders on this machine, sends
what it finds to your Shipline account, and keeps enough of the answer in a cache that the session
hook of Claude Code or Codex and the daily reminder work without the network.

What a sync sends is git and manifest metadata: folder names, the first lines of a README, commit
dates, subjects and counts, branch, tag and remote names, and detected platforms. A sync sends no
other file contents. The [privacy page](https://ship.entro314.com/privacy) lists all of it, and
the code that collects it is `internal/scan`. `shipline extract` is separate and off until you
run it or switch it on; what it reads and sends is described under Commands.

## Install

With Homebrew, on macOS or Linux:

```bash
brew install --cask entro314-labs/homebrew-tap/shipline
```

With the install script, which needs only `curl` and `tar`:

```bash
curl -fsSL https://raw.githubusercontent.com/entro314-labs/shipline-cli/main/install.sh | sh
```

It picks the build for this computer (macOS, or Linux on arm64 or amd64), checks it against the
release's checksums and puts `shipline` in `~/.local/bin`; `sh install.sh /some/dir` installs
elsewhere, and `SHIPLINE_VERSION=v0.4.0` names a release. Run it again to update. The macOS
build is signed and notarized.

With Go:

```bash
go install github.com/entro314-labs/shipline-cli/cmd/shipline@latest
```

The skills and the session hook for Claude Code are in the
[plugin](https://github.com/entro314-labs/shipline-claude-plugin).

## Set up

```bash
shipline login                         # opens the browser; approve the code
shipline roots add ~/code              # the folder whose children are your projects
shipline sync                          # scan, send the facts, cache the state
shipline config remind-at 13:00        # optional daily reminder
shipline config extract on             # optional: look for open work on Mondays and Thursdays
shipline service install               # sync every half hour, remind daily (launchd or systemd)
shipline setup codex                   # optional: connect Codex (Claude Code uses the plugin)
```

It runs on as many computers as you like. Each one gives itself a random id on its first sync
(`machine` in the config) and drops only its own missing folders, never another computer's.
Rebuild the binary on every computer: one built before 2026-11-23 cannot name itself, and its
folders are dropped by the next sync of a computer that can.

The config, with the device token, is `~/.config/shipline/config.json` (mode 0600). The cache is
`~/.cache/shipline/state.json`. Neither lives in a project folder.

## Commands

| Command | What it does |
|---|---|
| `shipline login [--url URL] [--name NAME]` | Signs this machine in with a device code you approve in the browser |
| `shipline roots [add\|remove PATH]` | The folders whose children are projects |
| `shipline sync [--github]` | Scans every folder under the roots (git facts, README head; with `--github`, visibility, licence, releases and workflow results through `gh`), stores them as dated snapshots, and refreshes the cache |
| `shipline status` | What is configured and when it last synced |
| `shipline scan PATH` | The facts of one folder as JSON |
| `shipline ops` | Every operation of the account, with its description |
| `shipline op NAME [JSON]` | Runs one, e.g. `shipline op item.add '{"slug":"boats","lane":"parking","text":"Dark mode"}'`. A broken rule is printed in words and exits 1 |
| `shipline hook session-start` | The `SessionStart` hook of Claude Code and Codex: prints the working state in a folder of a project that holds a slot, one short note in any other project folder, nothing elsewhere. Reads only the cache and always exits 0 |
| `shipline remind` | The daily reminder now: a notification, and a mail when `shipline config email` is set (macOS, through Mail.app) |
| `shipline snooze 2h\|tomorrow\|3d\|off` | Keeps the daily reminder quiet: for some hours, after which it shows again at the next sync (so within half an hour of the time asked); until tomorrow; or for up to two weeks. The Board's Today card does the same. A project you snoozed in the app is left out of the reminder by itself |
| `shipline snooze note 1d\|1w\|off [PATH]` | Stops the session note in a folder that is not your slot's project, for a day or a week. The working state of the project in a slot is never silenced. Kept in `~/.config/shipline/quiet.json` |
| `shipline extract [--dry-run] [--all] [--with claude\|codex] [SLUG …]` | Looks for work that was deferred, half-built, mocked or left open in each project's docs, memory files and the session transcripts of Claude Code and Codex, checks it against the code, and proposes what is still pending to the project's inbox. An agent does the reading on this machine, following the `ship-extract` skill: Claude Code when it is installed, Codex when only Codex is, or the one you name with `--with` or `shipline config extract-with`. The first line it prints says which, because that decides whose model reads your transcripts (Codex reading Claude Code transcripts sends them to OpenAI) and whose usage is spent. Only the items it finds are sent. The session is shut in. Claude Code can read and search, run git's read-only commands and the two Shipline operations it needs, and nothing else; it loads none of your own permission rules, starts no MCP server, has no network tool and cannot write a file. Codex runs in its read-only sandbox with none of your Codex configuration: it can read and run commands, cannot write a file and cannot reach the network, so the CLI fetches what the project already knows before it starts and sends the findings after it ends. Compressed Codex sessions (`.jsonl.zst`) are counted and not read. While a project is read, each step the agent takes is printed (files read, searches, commands), then what the run used: turns, time, tokens and, for Claude Code, cost. Without a slug it reads every project that is not done, frozen or composted and skips those with no commit and no transcript since the last pass; `--dry-run` prints and sends nothing |
| `shipline where [PATH]` | Which project a folder belongs to, as JSON |
| `shipline drift [--days N]` | One sentence on where the commits went |
| `shipline config remind-at\|email\|extract\|extract-with …` | When the reminder fires, whether it is also mailed, whether extraction runs on a schedule, and which agent reads for it (`claude`, `codex` or `auto`) |
| `shipline setup codex [--remove] [--skills DIR]` | Connects Codex. Adds the session hook to `~/.codex/hooks.json`, Shipline's MCP server to `~/.codex/config.toml` (signed in through `shipline mcp-headers`, so no token is written there), a note in `~/.codex/AGENTS.md` naming the skills, and links the skills into `~/.agents/skills`. Each file is merged into: what you have stays, a second run changes nothing, and `--remove` takes out what was added. One step is yours: Codex runs a new hook only after you trust it under `/hooks`. `--skills` names the folder of the skills (`skills` in a copy of the [plugin](https://github.com/entro314-labs/shipline-claude-plugin)) when they are not installed for Claude Code |
| `shipline version` | The version of the binary |
| `shipline mcp-headers` | Prints the sign-in header for Shipline's MCP server as JSON, for Claude Code's `headersHelper`. The token stays in the CLI's config file |
| `shipline service install\|uninstall` | The background service. With `shipline config extract on` it also runs `extract` on Mondays and Thursdays at 10:30 |

Folders whose name starts with `.` or `_` are not projects and are skipped. Folder names must be
unique across roots.

## Development

```bash
go vet ./... && go test ./...
```

Releases are built by GoReleaser when a version tag is pushed (`.goreleaser.yaml`,
`.github/workflows/release.yml`): archives for macOS and Linux with their checksums, signed, and
the Homebrew cask.

## License

LGPL-3.0-only. See [LICENSE](LICENSE) for the GNU Lesser General Public License, version 3, and
[COPYING](COPYING) for the GNU General Public License it builds on.
