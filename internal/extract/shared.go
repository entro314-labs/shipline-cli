package extract

import (
	"strings"
	"time"
)

// Cursor is where the search for open work last stood for one source of a project, as Shipline
// keeps it: "local:<folder>" for a folder on one of the owner's computers.
type Cursor struct {
	Source string    `json:"source"`
	SHA    *string   `json:"lastSha"`
	At     time.Time `json:"lastExtractedAt"`
}

// Elsewhere works out what a computer that never looked through a project can take over from one
// that did. names are the project's folders by the name Shipline knows them, paths where each is
// on this machine, heads the commit each stands at here, and changed lists the files changed in
// a folder since a commit (nil when that commit is not in the repository here).
//
// It answers when the other computer looked, the files changed since in each folder, and the
// folders that have not moved. A folder the other computer did not read, or whose commit this
// machine does not have, is left out of both: it gets a full read. ok is false when nothing can
// be taken over.
func Elsewhere(cursors []Cursor, names []string, paths, heads map[string]string, changed func(folder, sha string) []string) (at time.Time, files map[string][]string, unchanged []string, ok bool) {
	files = map[string][]string{}
	for _, name := range names {
		path, here := paths[name]
		if !here {
			continue
		}
		for _, cursor := range cursors {
			if cursor.Source != "local:"+name || cursor.SHA == nil || *cursor.SHA == "" {
				continue
			}
			sha := *cursor.SHA
			switch {
			case strings.HasPrefix(heads[path], sha) || strings.HasPrefix(sha, heads[path]) && heads[path] != "":
				unchanged = append(unchanged, path)
			default:
				list := changed(path, sha)
				if list == nil {
					continue
				}
				files[path] = list
			}
			if cursor.At.After(at) {
				at = cursor.At
			}
		}
	}
	return at, files, unchanged, !at.IsZero()
}
