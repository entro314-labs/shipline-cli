package state

import (
	"os"
	"path/filepath"
	"testing"
)

// tree makes the folders named, below a temporary folder whose symbolic links are followed (on
// macOS the temporary folder itself sits behind one).
func tree(t *testing.T, dirs ...string) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(filepath.Join(base, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return base
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFolderUnder(t *testing.T) {
	base := tree(t, "code/boats/src", "code/_tools/x", "code/.hidden/x", "code/node_modules/pkg", "code/work/api/cmd", "elsewhere")
	code, work := filepath.Join(base, "code"), filepath.Join(base, "code", "work")
	for _, tc := range []struct {
		name  string
		dir   string
		roots []string
		want  string
		ok    bool
	}{
		{"a folder below a root", filepath.Join(code, "boats", "src"), []string{code}, "boats", true},
		{"the root itself", code, []string{code}, "", false},
		{"outside every root", filepath.Join(base, "elsewhere"), []string{code}, "", false},
		{"an underscored folder", filepath.Join(code, "_tools", "x"), []string{code}, "", false},
		{"a hidden folder", filepath.Join(code, ".hidden", "x"), []string{code}, "", false},
		{"node_modules, which the scan leaves out", filepath.Join(code, "node_modules", "pkg"), []string{code}, "", false},
		{"nested roots, outer first", filepath.Join(work, "api", "cmd"), []string{code, work}, "api", true},
		{"nested roots, inner first", filepath.Join(work, "api", "cmd"), []string{work, code}, "api", true},
		{"the inner root itself is a folder of the outer", work, []string{code, work}, "work", true},
	} {
		if got, ok := FolderUnder(tc.dir, tc.roots); got != tc.want || ok != tc.ok {
			t.Errorf("%s: got %q, %v; want %q, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestFolderUnderFollowsSymbolicLinks(t *testing.T) {
	base := tree(t, "real/boats/src")
	link := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(base, "real"), link); err != nil {
		t.Fatal(err)
	}
	// The root was added through the link and the agent reports the real path, and the reverse.
	for _, tc := range []struct{ dir, root string }{
		{filepath.Join(base, "real", "boats", "src"), link},
		{filepath.Join(link, "boats", "src"), filepath.Join(base, "real")},
	} {
		if got, ok := FolderUnder(tc.dir, []string{tc.root}); !ok || got != "boats" {
			t.Errorf("%s under %s: got %q, %v; want boats", tc.dir, tc.root, got, ok)
		}
	}
}

func TestFolderUnderTakesALinkedWorktreeForItsRepository(t *testing.T) {
	base := tree(t, "code/boats/.git/worktrees/fix", "worktrees/fix/src", "code/boats/vendor/lib")
	main := filepath.Join(base, "code", "boats")
	put(t, filepath.Join(main, ".git", "worktrees", "fix", "commondir"), "../..\n")
	put(t, filepath.Join(base, "worktrees", "fix", ".git"), "gitdir: "+filepath.Join(main, ".git", "worktrees", "fix")+"\n")
	// A submodule has a .git file too, and no commondir: it is not a worktree.
	put(t, filepath.Join(main, "vendor", "lib", ".git"), "gitdir: ../../.git/modules/lib\n")
	if err := os.MkdirAll(filepath.Join(main, ".git", "modules", "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	roots := []string{filepath.Join(base, "code")}
	if got, ok := FolderUnder(filepath.Join(base, "worktrees", "fix", "src"), roots); !ok || got != "boats" {
		t.Errorf("a worktree outside every root: got %q, %v; want boats", got, ok)
	}
	if got, ok := FolderUnder(filepath.Join(main, "vendor", "lib"), roots); !ok || got != "boats" {
		t.Errorf("a submodule: got %q, %v; want boats", got, ok)
	}
}
