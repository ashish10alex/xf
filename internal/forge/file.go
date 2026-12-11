package forge

import (
	"strconv"
	"strings"
)

// FileURL is the host's page for a file (or directory, when dir is true) at
// ref (a branch name or commit SHA). line and endLine are 1-based line
// numbers; when line > 0 and !dir the URL anchors that line, or the range
// line..endLine when endLine > line.
func FileURL(repo Repo, ref, filePath string, line, endLine int, dir bool) string {
	kind := "blob"
	if dir {
		kind = "tree"
	}
	seg := "/" + kind + "/"
	if repo.Kind == GitLab {
		seg = "/-/" + kind + "/"
	}
	u := repo.Web + seg + escapeRef(ref)
	if p := strings.Trim(strings.ReplaceAll(filePath, "\\", "/"), "/"); p != "" {
		u += "/" + escapeRef(p)
	}
	if !dir && line > 0 {
		u += "#L" + strconv.Itoa(line)
		if endLine > line {
			if repo.Kind == GitLab {
				u += "-" + strconv.Itoa(endLine)
			} else {
				u += "-L" + strconv.Itoa(endLine)
			}
		}
	}
	return u
}
