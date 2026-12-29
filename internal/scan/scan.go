// Package scan collects the same facts about a project folder every time.
//
// Every command is run with an argument list, never through a shell, and a fact that could not
// be collected is named in Errors, so a failed lookup is never mistaken for "nothing there".
// The facts are a snapshot: they say where work went, not what a project is worth.
package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Looked is something the scan looked for. Set says the lookup ran; Value is nil when it found
// nothing. An unset one is left out of the JSON, so "there is none" (null) and "nobody looked"
// (absent) stay apart for whoever reads the facts.
type Looked struct {
	Set   bool
	Value *string
}

// IsZero makes `omitzero` leave out a lookup that never ran.
func (l Looked) IsZero() bool { return !l.Set }

// MarshalJSON writes the value, or null when the lookup found nothing.
func (l Looked) MarshalJSON() ([]byte, error) { return json.Marshal(l.Value) }

// LookedLines is Looked for a list of lines: null when the scan looked and found none.
type LookedLines struct {
	Set   bool
	Value []string
}

// IsZero makes `omitzero` leave out a lookup that never ran.
func (l LookedLines) IsZero() bool { return !l.Set }

// MarshalJSON writes the lines, or null when there are none.
func (l LookedLines) MarshalJSON() ([]byte, error) {
	if len(l.Value) == 0 {
		return []byte("null"), nil
	}
	return json.Marshal(l.Value)
}

// GitHub is what the gh CLI knows about a repository. A field GitHub was asked about and has
// nothing for goes out as null or empty; one that could not be asked is left out.
type GitHub struct {
	Visibility        *string             `json:"visibility,omitempty"`
	Licence           Looked              `json:"licence,omitzero"`
	LatestRelease     Looked              `json:"latestRelease,omitzero"`
	LatestReleaseDate *string             `json:"latestReleaseDate,omitempty"`
	WorkflowRuns      map[string][]string `json:"workflowRuns,omitzero"`
}

// Manifest is the package manifest and version found at the project root.
type Manifest struct {
	File    string  `json:"file"`
	Version *string `json:"version"`
}

// Facts is one folder's snapshot, in the shape the server stores (folderFactsSchema).
type Facts struct {
	IsGit        bool `json:"isGit"`
	TotalCommits *int `json:"totalCommits,omitempty"`
	Commits7d    *int `json:"commits7d,omitempty"`
	Commits30d   *int `json:"commits30d,omitempty"`
	// CommitDays counts the owner's commits of the last year on any branch by the local day they
	// were written, for the activity view.
	CommitDays      map[string]int `json:"commitDays,omitzero"`
	LastCommitDate  *string        `json:"lastCommitDate,omitempty"`
	LastSubjects    []string       `json:"lastSubjects,omitempty"`
	Branch          Looked         `json:"branch,omitzero"`
	DirtyFiles      *int           `json:"dirtyFiles,omitempty"`
	LastTag         Looked         `json:"lastTag,omitzero"`
	LastTagDate     *string        `json:"lastTagDate,omitempty"`
	CommitsSinceTag *int           `json:"commitsSinceTag,omitempty"`
	CommitTypes     map[string]int `json:"commitTypes,omitzero"`
	// RootCommit is the repository's first commit (the smallest id when it has several roots).
	// With the remote it tells two different folders of one name on two computers apart.
	RootCommit        *string     `json:"rootCommit,omitempty"`
	HeadSHA           *string     `json:"headSha,omitempty"`
	Remote            Looked      `json:"remote,omitzero"`
	UnpushedCommits   *int        `json:"unpushedCommits,omitempty"`
	Manifest          *Manifest   `json:"manifest,omitempty"`
	DetectedPlatforms []string    `json:"detectedPlatforms,omitempty"`
	HasDockerfile     *bool       `json:"hasDockerfile,omitempty"`
	Readme            LookedLines `json:"readme,omitzero"`
	GitHub            *GitHub     `json:"github,omitempty"`
	Errors            []string    `json:"errors"`
}

var (
	commitType = regexp.MustCompile(`^([a-z]+)(\([^)]*\))?!?:`)
	githubURL  = regexp.MustCompile(`github\.com[:/](.+?)(?:\.git)?/?$`)
	readmes    = []string{"README.md", "readme.md", "Readme.md", "README.mdx", "README"}
	tomlVer    = regexp.MustCompile(`(?m)^\s*version\s*=\s*"([^"]+)"`)
	yamlVer    = regexp.MustCompile(`(?m)^\s*version\s*:\s*([^\s#]+)`)
)

const commandTimeout = 30 * time.Second

func run(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		reason := strings.TrimSpace(stderr.String())
		if reason == "" {
			reason = err.Error()
		}
		return "", fmt.Errorf("%s", reason)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// ownCommits is the git filter for the commits of the person at this computer: the addresses git is
// configured with here, for every repository and for this one, and their name with an address
// GitHub gives, which is what a commit made on its website carries. In a fork the rest is the work
// of the people upstream. Without an address there is nobody to tell apart, and every commit counts.
func ownCommits(ctx context.Context, repo string) []string {
	out, err := run(ctx, "git", "-C", repo, "config", "--get-all", "user.email")
	if err != nil || out == "" {
		return nil
	}
	filter := []string{"--extended-regexp", "--regexp-ignore-case"}
	for _, email := range lines(out) {
		filter = append(filter, "--author=<"+regexp.QuoteMeta(email)+">")
	}
	if name, err := run(ctx, "git", "-C", repo, "config", "user.name"); err == nil && name != "" {
		filter = append(filter, "--author=^"+regexp.QuoteMeta(name)+` <[^>]*@users\.noreply\.github\.com>`)
	}
	return filter
}

func cut(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit])
}

func lines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// CommitTypes counts commit subjects by conventional-commit type; merges and everything else
// are counted separately.
func CommitTypes(subjects []string) map[string]int {
	counts := map[string]int{}
	for _, subject := range subjects {
		switch match := commitType.FindStringSubmatch(subject); {
		case match != nil:
			counts[match[1]]++
		case strings.HasPrefix(subject, "Merge "):
			counts["merge"]++
		default:
			counts["other"]++
		}
	}
	return counts
}

// Readme returns the first non-empty lines of a folder's README, or nil when it has none.
func Readme(folder string, limit int) []string {
	for _, name := range readmes {
		data, err := os.ReadFile(filepath.Join(folder, name))
		if err != nil {
			continue
		}
		var out []string
		for line := range strings.SplitSeq(string(data), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			out = append(out, cut(strings.ToValidUTF8(line, ""), 200))
			if len(out) == limit {
				break
			}
		}
		return out
	}
	return nil
}

// Folder collects the facts of one folder. With github set, it also asks the gh CLI.
func Folder(ctx context.Context, path string, github bool) Facts {
	facts := Facts{Errors: []string{}}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		facts.Errors = append(facts.Errors, "folder does not exist")
		return facts
	}
	facts.Readme = LookedLines{Set: true, Value: Readme(path, 25)}
	facts.Manifest = detectManifest(path)
	platforms, hasDocker := detectPlatforms(path)
	if len(platforms) > 0 {
		facts.DetectedPlatforms = platforms
	}
	if hasDocker {
		facts.HasDockerfile = &hasDocker
	}
	if _, err := os.Stat(filepath.Join(path, ".git")); err != nil {
		return facts
	}
	facts.IsGit = true

	git := func(args ...string) (string, bool) {
		out, err := run(ctx, "git", append([]string{"-C", path}, args...)...)
		if err != nil {
			facts.Errors = append(facts.Errors, cut(fmt.Sprintf("git %s: %v", strings.Join(args, " "), err), 400))
			return "", false
		}
		return out, true
	}
	count := func(args ...string) *int {
		out, ok := git(append([]string{"rev-list", "--count"}, args...)...)
		if !ok {
			return nil
		}
		n, err := strconv.Atoi(out)
		if err != nil {
			return nil
		}
		return &n
	}
	text := func(args ...string) *string {
		out, ok := git(args...)
		if !ok || out == "" {
			return nil
		}
		return &out
	}

	head, err := run(ctx, "git", "-C", path, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		zero := 0
		facts.TotalCommits = &zero
		return facts
	}
	if head != "" {
		facts.HeadSHA = &head
	}
	facts.TotalCommits = count("HEAD")
	// Recent activity is the owner's own, on every branch, so work on a feature branch is seen.
	own := ownCommits(ctx, path)
	facts.Commits7d = count(append([]string{"--since=7.days", "--all"}, own...)...)
	facts.Commits30d = count(append([]string{"--since=30.days", "--all"}, own...)...)
	if out, ok := git(append([]string{"log", "--all", "--since=1.year", "--format=%ad", "--date=short-local"}, own...)...); ok {
		// A year without commits is said as an empty count, not left out.
		facts.CommitDays = CountDays(lines(out))
	}
	if out, ok := git("rev-list", "--max-parents=0", "HEAD"); ok {
		roots := lines(out)
		sort.Strings(roots)
		if len(roots) > 0 {
			facts.RootCommit = &roots[0]
		}
	}
	facts.LastCommitDate = text("log", "-1", "--format=%cs")
	if out, ok := git("log", "-8", "--format=%cs %s"); ok {
		for _, line := range lines(out) {
			facts.LastSubjects = append(facts.LastSubjects, cut(line, 200))
		}
	}
	// No branch is an ordinary state too (a detached HEAD), and it is said.
	if out, ok := git("branch", "--show-current"); ok {
		facts.Branch = Looked{Set: true}
		if out != "" {
			facts.Branch.Value = &out
		}
	}
	if out, ok := git("status", "--porcelain"); ok {
		dirty := len(lines(out))
		facts.DirtyFiles = &dirty
	}

	// No tag is an ordinary state, not an error, and it is said: lastTag goes out as null.
	facts.LastTag = Looked{Set: true}
	if tag, err := run(ctx, "git", "-C", path, "describe", "--tags", "--abbrev=0"); err == nil && tag != "" {
		facts.LastTag.Value = &tag
		facts.LastTagDate = text("log", "-1", "--format=%cs", tag)
		facts.CommitsSinceTag = count(tag + "..HEAD")
		if out, ok := git("log", tag+"..HEAD", "--format=%s"); ok {
			facts.CommitTypes = CommitTypes(lines(out))
		}
	} else if out, ok := git("log", "-60", "--format=%s"); ok {
		facts.CommitTypes = CommitTypes(lines(out))
	}

	// No remote is an ordinary state too: the history then exists only on this machine. It is
	// said, as null, so "no remote" is not read as "nobody looked".
	facts.Remote = Looked{Set: true}
	if url, err := run(ctx, "git", "-C", path, "remote", "get-url", "origin"); err == nil && url != "" {
		remote := url
		match := githubURL.FindStringSubmatch(url)
		if match != nil {
			remote = match[1]
		}
		facts.Remote.Value = &remote
		facts.UnpushedCommits = count("--branches", "--not", "--remotes")
		if github && match != nil {
			facts.GitHub = gitHubFacts(ctx, match[1], &facts.Errors)
		}
	}
	return facts
}

func gitHubFacts(ctx context.Context, repo string, errs *[]string) *GitHub {
	found := &GitHub{}
	if out, err := run(ctx, "gh", "repo", "view", repo, "--json", "visibility,licenseInfo,latestRelease"); err != nil {
		*errs = append(*errs, cut(fmt.Sprintf("gh repo view %s: %v", repo, err), 400))
	} else {
		var data struct {
			Visibility  *string `json:"visibility"`
			LicenseInfo *struct {
				Name string `json:"name"`
			} `json:"licenseInfo"`
			LatestRelease *struct {
				TagName     string `json:"tagName"`
				PublishedAt string `json:"publishedAt"`
			} `json:"latestRelease"`
		}
		if err := json.Unmarshal([]byte(out), &data); err != nil {
			*errs = append(*errs, fmt.Sprintf("gh repo view %s: unreadable answer", repo))
		} else {
			found.Visibility = data.Visibility
			found.Licence = Looked{Set: true}
			if data.LicenseInfo != nil && data.LicenseInfo.Name != "" {
				found.Licence.Value = &data.LicenseInfo.Name
			}
			// GitHub answered: no release is then a fact, and goes out as null.
			found.LatestRelease = Looked{Set: true}
			if data.LatestRelease != nil && data.LatestRelease.TagName != "" {
				found.LatestRelease.Value = &data.LatestRelease.TagName
				if len(data.LatestRelease.PublishedAt) >= 10 {
					date := data.LatestRelease.PublishedAt[:10]
					found.LatestReleaseDate = &date
				}
			}
		}
	}
	if out, err := run(ctx, "gh", "run", "list", "-R", repo, "-L", "20", "--json", "workflowName,conclusion,createdAt"); err != nil {
		*errs = append(*errs, cut(fmt.Sprintf("gh run list %s: %v", repo, err), 400))
	} else {
		var runs []struct {
			WorkflowName string `json:"workflowName"`
			Conclusion   string `json:"conclusion"`
			CreatedAt    string `json:"createdAt"`
		}
		if err := json.Unmarshal([]byte(out), &runs); err != nil {
			*errs = append(*errs, fmt.Sprintf("gh run list %s: unreadable answer", repo))
		} else {
			// GitHub answered: no runs is then an empty list, not a missing one.
			found.WorkflowRuns = map[string][]string{}
			for _, item := range runs {
				if len(found.WorkflowRuns[item.WorkflowName]) >= 5 || len(item.CreatedAt) < 10 {
					continue
				}
				conclusion := item.Conclusion
				if conclusion == "" {
					conclusion = "running"
				}
				found.WorkflowRuns[item.WorkflowName] = append(found.WorkflowRuns[item.WorkflowName], item.CreatedAt[:10]+" "+conclusion)
			}
		}
	}
	return found
}

// List returns the project folders directly inside a root: every directory except hidden ones
// and those starting with an underscore, which hold tooling rather than a project.
func List(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", root, err)
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "node_modules" {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// MainWorktree returns the main working tree of the repository that dir is in a linked worktree of
// (git worktree add), or "" when dir is in no repository, in a main working tree or in a
// submodule. An agent often works in a linked worktree outside every root, and that work belongs
// to the project of the repository it was made from. It reads git's own files and runs nothing,
// so the session hook can afford it. For a bare repository it is the repository's own folder.
func MainWorktree(dir string) string {
	for at := filepath.Clean(dir); ; at = filepath.Dir(at) {
		link := filepath.Join(at, ".git")
		if info, err := os.Lstat(link); err == nil {
			if info.IsDir() {
				return ""
			}
			return mainOf(at, link)
		}
		if filepath.Dir(at) == at {
			return ""
		}
	}
}

// mainOf follows a worktree's .git file to the repository it belongs to.
func mainOf(worktree, link string) string {
	data, err := os.ReadFile(link)
	if err != nil {
		return ""
	}
	gitDir, found := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
	if !found {
		return ""
	}
	if gitDir = strings.TrimSpace(gitDir); !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(worktree, gitDir)
	}
	// Only a linked worktree's git folder names a common one; a submodule's does not.
	data, err = os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return ""
	}
	common := strings.TrimSpace(string(data))
	if !filepath.IsAbs(common) {
		common = filepath.Join(gitDir, common)
	}
	if common = filepath.Clean(common); filepath.Base(common) == ".git" {
		return filepath.Dir(common)
	}
	return common
}

// Found is a project folder of this machine and the name it goes by in Shipline.
type Found struct{ Name, Path string }

// Folders lists the project folders of every root. A folder goes by its own name. When an
// earlier root already has a folder of that name, it goes by the end of its root's path too,
// as in "personal/api": the first root keeps the plain name, so adding a root never renames a
// folder that was synced before, and a real folder name holds no slash to be mistaken for one.
func Folders(roots []string) ([]Found, error) {
	var found []Found
	taken := map[string]bool{}
	for at, root := range roots {
		names, err := List(root)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			goesBy := name
			if taken[name] {
				goesBy = tail(roots, at) + "/" + name
			}
			taken[name] = true
			found = append(found, Found{goesBy, filepath.Join(root, name)})
		}
	}
	return found, nil
}

// tail is the shortest end of a root's path that no earlier root ends with; the whole path when
// every shorter end is shared.
func tail(roots []string, at int) string {
	sep := string(filepath.Separator)
	parts := strings.Split(strings.Trim(roots[at], sep), sep)
	for from := len(parts) - 1; from >= 0; from-- {
		end := sep + strings.Join(parts[from:], sep)
		shared := slices.ContainsFunc(roots[:at], func(earlier string) bool { return strings.HasSuffix(earlier, end) })
		if !shared {
			return filepath.ToSlash(end[len(sep):])
		}
	}
	return filepath.ToSlash(roots[at])
}

// CountDays counts how often each day occurs in a list of dates.
func CountDays(dates []string) map[string]int {
	days := map[string]int{}
	for _, date := range dates {
		days[date]++
	}
	return days
}

// CommitsSince counts the owner's commits on any branch in the last days for a project folder. A folder
// that is not itself a repository is counted through the repositories directly inside it. A
// repository that cannot be read counts as zero.
func CommitsSince(ctx context.Context, folder string, days int) int {
	repos := []string{folder}
	if _, err := os.Stat(filepath.Join(folder, ".git")); err != nil {
		repos = nil
		entries, err := os.ReadDir(folder)
		if err != nil {
			return 0
		}
		for _, entry := range entries {
			child := filepath.Join(folder, entry.Name())
			if _, err := os.Stat(filepath.Join(child, ".git")); entry.IsDir() && err == nil {
				repos = append(repos, child)
			}
		}
	}
	total := 0
	for _, repo := range repos {
		args := []string{"-C", repo, "rev-list", "--count", "--all", fmt.Sprintf("--since=%d.days", days)}
		out, err := run(ctx, "git", append(args, ownCommits(ctx, repo)...)...)
		if err != nil {
			continue
		}
		if n, err := strconv.Atoi(out); err == nil {
			total += n
		}
	}
	return total
}

// HeadSHA returns the repository's current HEAD commit SHA, or empty when unavailable.
func HeadSHA(ctx context.Context, folder string) string {
	out, err := run(ctx, "git", "-C", folder, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		return ""
	}
	return out
}

// HasCommit says whether a repository holds a commit: one that another computer read up to may
// not have been fetched here yet.
func HasCommit(ctx context.Context, folder, sha string) bool {
	_, err := run(ctx, "git", "-C", folder, "cat-file", "-e", sha+"^{commit}")
	return err == nil
}

// ChangedFilesSince returns unique repository-relative paths changed between baseSHA and HEAD
// plus any uncommitted working-tree changes, capped at 200 entries.
func ChangedFilesSince(ctx context.Context, folder, baseSHA string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(raw string) {
		for _, line := range lines(raw) {
			p := strings.TrimSpace(line)
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			out = append(out, p)
			if len(out) >= 200 {
				return
			}
		}
	}
	if baseSHA != "" {
		if diff, err := run(ctx, "git", "-C", folder, "diff", "--name-only", baseSHA+"..HEAD"); err == nil {
			add(diff)
		}
	}
	if status, err := run(ctx, "git", "-C", folder, "status", "--porcelain"); err == nil {
		for _, line := range lines(status) {
			if len(line) > 3 {
				add(line[3:])
			}
		}
	}
	sort.Strings(out)
	return out
}

func detectManifest(folder string) *Manifest {
	if data, err := os.ReadFile(filepath.Join(folder, "package.json")); err == nil {
		var pkg struct {
			Version string `json:"version"`
		}
		_ = json.Unmarshal(data, &pkg)
		var v *string
		if s := strings.TrimSpace(pkg.Version); s != "" {
			v = &s
		}
		return &Manifest{File: "package.json", Version: v}
	}
	for _, name := range []string{"Cargo.toml", "pyproject.toml"} {
		if data, err := os.ReadFile(filepath.Join(folder, name)); err == nil {
			var v *string
			if match := tomlVer.FindSubmatch(data); len(match) > 1 {
				s := string(match[1])
				v = &s
			}
			return &Manifest{File: name, Version: v}
		}
	}
	if data, err := os.ReadFile(filepath.Join(folder, "pubspec.yaml")); err == nil {
		var v *string
		if match := yamlVer.FindSubmatch(data); len(match) > 1 {
			s := string(match[1])
			v = &s
		}
		return &Manifest{File: "pubspec.yaml", Version: v}
	}
	return nil
}

func detectPlatforms(folder string) ([]string, bool) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, false
	}
	names := map[string]bool{}
	for _, entry := range entries {
		names[strings.ToLower(entry.Name())] = true
	}
	hasSuffix := func(suffix string) bool {
		for name := range names {
			if strings.HasSuffix(name, suffix) {
				return true
			}
		}
		return false
	}
	hasDocker := names["dockerfile"] || names["docker-compose.yml"] || names["docker-compose.yaml"] || names["compose.yaml"]
	found := map[string]bool{}
	if hasDocker {
		found["docker"] = true
	}
	if names["src-tauri"] || names["tauri.conf.json"] || names["electron-builder.yml"] || names["electron-builder.json"] {
		found["desktop"] = true
	}
	if names["ios"] || names["info.plist"] || names["podfile"] || hasSuffix(".xcodeproj") || hasSuffix(".xcworkspace") {
		found["ios"] = true
	}
	if names["android"] || names["build.gradle"] || names["build.gradle.kts"] {
		found["android"] = true
	}
	if names["app.json"] && (names["ios"] || names["android"]) {
		found["mobile"] = true
	}
	if names["manifest.json"] && !names["package.json"] {
		found["extension"] = true
	}
	if names["cmd"] && names["go.mod"] {
		found["cli"] = true
	}
	if names["next.config.js"] || names["next.config.ts"] || names["next.config.mjs"] || names["vite.config.ts"] || names["astro.config.mjs"] || names["wrangler.toml"] || names["wrangler.jsonc"] || names["cloudflare.config.ts"] {
		found["web"] = true
	}
	order := []string{"web", "desktop", "ios", "android", "mobile", "cli", "extension", "library", "api", "docker"}
	var out []string
	for _, p := range order {
		if found[p] {
			out = append(out, p)
		}
	}
	return out, hasDocker
}
