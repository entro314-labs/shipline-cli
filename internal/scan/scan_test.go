package scan

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func git(t *testing.T, repo string, args ...string) {
	t.Helper()
	full := append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)
	if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func commit(t *testing.T, repo, message string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte(message), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", message)
}

func newRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	git(t, repo, "init", "-q", "-b", "main")
	return repo
}

func TestCommitTypes(t *testing.T) {
	got := CommitTypes([]string{"feat: a", "feat(ui): b", "fix!: c", "Merge branch 'x'", "wip", "docs(api)!: d"})
	want := map[string]int{"feat": 2, "fix": 1, "merge": 1, "other": 1, "docs": 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestFolderWithTag(t *testing.T) {
	repo := newRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# App\n\nDoes a thing.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commit(t, repo, "feat: first")
	git(t, repo, "tag", "v1.0.0")
	commit(t, repo, "fix: second")
	commit(t, repo, "feat(ui): third")
	if err := os.WriteFile(filepath.Join(repo, "loose.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	facts := Folder(context.Background(), repo, false)
	if len(facts.Errors) != 0 {
		t.Fatalf("errors: %v", facts.Errors)
	}
	if !facts.IsGit || *facts.TotalCommits != 3 || *facts.Commits30d != 3 {
		t.Fatalf("commit counts wrong: %+v", facts)
	}
	if facts.LastTag.Value == nil || *facts.LastTag.Value != "v1.0.0" || *facts.CommitsSinceTag != 2 {
		t.Fatalf("tag facts wrong: tag %v since %v", facts.LastTag.Value, *facts.CommitsSinceTag)
	}
	if want := map[string]int{"fix": 1, "feat": 1}; !reflect.DeepEqual(facts.CommitTypes, want) {
		t.Fatalf("types %v, want %v", facts.CommitTypes, want)
	}
	if *facts.DirtyFiles != 1 || facts.Branch.Value == nil || *facts.Branch.Value != "main" {
		t.Fatalf("working tree wrong: dirty %d branch %v", *facts.DirtyFiles, facts.Branch.Value)
	}
	if facts.Remote.Value != nil || facts.UnpushedCommits != nil {
		t.Fatalf("a repository without a remote reported one")
	}
	// What the scan looked for and did not find is said, as null: no remote, and in the other
	// test no README. The first commit names the repository.
	sent, err := json.Marshal(facts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sent), `"remote":null`) || facts.RootCommit == nil || len(*facts.RootCommit) != 40 {
		t.Fatalf("no remote is not said, or the first commit is missing: %s", sent)
	}
	if want := []string{"# App", "Does a thing."}; !reflect.DeepEqual(facts.Readme.Value, want) {
		t.Fatalf("readme %v, want %v", facts.Readme.Value, want)
	}
	if len(facts.LastSubjects) != 3 {
		t.Fatalf("subjects: %v", facts.LastSubjects)
	}
}

func TestFolderWithoutTagAndWithRemote(t *testing.T) {
	repo := newRepo(t)
	commit(t, repo, "chore: one")
	git(t, repo, "remote", "add", "origin", "git@github.com:someone/app.git")
	facts := Folder(context.Background(), repo, false)
	if facts.LastTag.Value != nil || facts.CommitsSinceTag != nil {
		t.Fatalf("an untagged repository reported a tag")
	}
	// "No tags" has to reach the server as a fact of its own: left out, it reads as "not looked at".
	sent, err := json.Marshal(facts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sent), `"lastTag":null`) {
		t.Fatalf("an untagged repository does not say it has no tag: %s", sent)
	}
	if want := map[string]int{"chore": 1}; !reflect.DeepEqual(facts.CommitTypes, want) {
		t.Fatalf("types %v, want %v", facts.CommitTypes, want)
	}
	if facts.Remote.Value == nil || *facts.Remote.Value != "someone/app" || *facts.UnpushedCommits != 1 {
		t.Fatalf("remote %v unpushed %v", facts.Remote.Value, *facts.UnpushedCommits)
	}
	if !strings.Contains(string(sent), `"readme":null`) || !strings.Contains(string(sent), `"branch":"main"`) {
		t.Fatalf("no README is not said, or the branch is missing: %s", sent)
	}
}

func TestFolderEdges(t *testing.T) {
	if facts := Folder(context.Background(), newRepo(t), false); *facts.TotalCommits != 0 || len(facts.Errors) != 0 {
		t.Fatalf("empty repository: %+v", facts)
	}
	plain := t.TempDir()
	facts := Folder(context.Background(), plain, false)
	if facts.IsGit || facts.Readme.Value != nil || facts.Errors == nil {
		t.Fatalf("plain folder: %+v", facts)
	}
	// Nobody looked for a tag in a folder that is no repository, so none is reported either way.
	if sent, err := json.Marshal(facts); err != nil || strings.Contains(string(sent), "lastTag") {
		t.Fatalf("a plain folder says something about tags: %s (%v)", sent, err)
	}
	missing := Folder(context.Background(), filepath.Join(plain, "nope"), false)
	if !reflect.DeepEqual(missing.Errors, []string{"folder does not exist"}) {
		t.Fatalf("missing folder: %v", missing.Errors)
	}
}

func TestListSkipsHiddenAndToolingFolders(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"beta", "alpha", ".git", "_shipping", "node_modules"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "file.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := List(root)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"alpha", "beta"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestCountDays(t *testing.T) {
	got := CountDays([]string{"2026-11-22", "2026-11-22", "2026-11-20"})
	if got["2026-11-22"] != 2 || got["2026-11-20"] != 1 || len(got) != 2 {
		t.Fatalf("CountDays = %v", got)
	}
}

func TestManifestPlatformDetectionAndChangedFiles(t *testing.T) {
	repo := newRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "package.json"), []byte(`{"name":"demo-app","version":"1.4.2"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "vite.config.ts"), []byte("export default {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commit(t, repo, "feat: initial")
	base := HeadSHA(context.Background(), repo)
	if len(base) != 40 {
		t.Fatalf("HeadSHA = %q, want 40-char sha", base)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.md"), []byte("open item\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commit(t, repo, "docs: add notes")
	if err := os.WriteFile(filepath.Join(repo, "draft.md"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	facts := Folder(context.Background(), repo, false)
	if facts.HeadSHA == nil || *facts.HeadSHA == base {
		t.Fatalf("HeadSHA = %v, want new commit", facts.HeadSHA)
	}
	if facts.Manifest == nil || facts.Manifest.File != "package.json" || facts.Manifest.Version == nil || *facts.Manifest.Version != "1.4.2" {
		t.Fatalf("Manifest = %+v", facts.Manifest)
	}
	if facts.HasDockerfile == nil || !*facts.HasDockerfile {
		t.Fatal("HasDockerfile should be true")
	}
	if !reflect.DeepEqual(facts.DetectedPlatforms, []string{"web", "docker"}) {
		t.Fatalf("DetectedPlatforms = %v, want [web docker]", facts.DetectedPlatforms)
	}

	changed := ChangedFilesSince(context.Background(), repo, base)
	if !reflect.DeepEqual(changed, []string{"draft.md", "file.txt", "notes.md"}) {
		t.Fatalf("ChangedFilesSince = %v", changed)
	}
}
