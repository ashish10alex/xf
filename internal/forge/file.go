package forge

import "strings"

// FileURL is the host's page for a file (or directory, when dir is true) at
// ref (a branch name or commit SHA).
func FileURL(repo Repo, ref, filePath string, dir bool) string {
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
	return u
}
