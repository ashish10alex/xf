package web

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ashish10alex/xf/internal/forge"
	"github.com/ashish10alex/xf/internal/gitscm"
)

// fileURLView is GET /api/forge/file's answer: the file's page on GitLab
// or GitHub, or why one couldn't be built.
type fileURLView struct {
	URL     string     `json:"url,omitempty"`
	Kind    forge.Kind `json:"kind,omitempty"`
	Host    string     `json:"host,omitempty"`
	Ref     string     `json:"ref,omitempty"`
	Path    string     `json:"path,omitempty"`
	Message string     `json:"message,omitempty"`
}

// forgeFile answers with ?file's page on the repository's configured
// GitHub or GitLab host (including ?line / ?endLine anchors when given).
// Opening a file in the browser needs no API token.
func (p *projectState) forgeFile(w http.ResponseWriter, r *http.Request) {
	if p.forgeCfg == nil || p.forgeCfg.Hosts == nil {
		writeJSON(w, fileURLView{Message: "Git hosting isn't available here"})
		return
	}
	rawFile := r.URL.Query().Get("file")
	rel, ok := p.projectRel("", rawFile)
	if !ok || rel == ".git" || strings.HasPrefix(rel, ".git/") {
		writeJSON(w, fileURLView{Message: "not a file in the project"})
		return
	}
	line := parsePositiveInt(r.URL.Query().Get("line"))
	endLine := parsePositiveInt(r.URL.Query().Get("endLine"))
	if endLine <= line {
		endLine = 0
	}
	isDir := rel == ""
	if rel != "" {
		if fi, err := os.Stat(filepath.Join(p.deps.Root, filepath.FromSlash(rel))); err == nil && fi.IsDir() {
			isDir = true
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
	defer cancel()
	g, err := gitscm.Open(ctx, p.deps.Root)
	if err != nil {
		writeJSON(w, fileURLView{Message: "not a git repository"})
		return
	}
	st, err := g.Status(ctx)
	if err != nil {
		writeJSON(w, fileURLView{Message: err.Error()})
		return
	}
	remote := "origin"
	if st.Branch != "" {
		remote = forge.PushRemote(ctx, g.Top, st.Branch)
	}
	raw, err := forge.RemoteURL(ctx, g.Top, remote)
	if err != nil && remote == "origin" {
		if remotes := forge.Remotes(ctx, g.Top); len(remotes) == 1 {
			remote = remotes[0]
			raw, err = forge.RemoteURL(ctx, g.Top, remote)
		}
	}
	if err != nil {
		writeJSON(w, fileURLView{Message: err.Error()})
		return
	}
	rm, ok := forge.ParseRemote(raw)
	if !ok {
		writeJSON(w, fileURLView{Message: remote + "'s URL isn't one xf can read: " + raw})
		return
	}
	a, ok := forge.Match(ctx, p.forgeCfg.Hosts, rm)
	if !ok {
		writeJSON(w, fileURLView{Message: rm.Host + " isn't a host xf knows: add it in Settings › Git"})
		return
	}
	ref, note, errMsg := p.remoteFileRef(ctx, g, st, remote)
	if errMsg != "" {
		writeJSON(w, fileURLView{Message: errMsg})
		return
	}
	repoPath := strings.Trim(g.Prefix+rel, "/")
	repo := forge.RepoAt(a.Kind, a.Name, rm.Path)
	u := forge.FileURL(repo, ref, repoPath, line, endLine, isDir)
	label := rel
	if label == "" {
		label = repo.Path
	}
	msg := "opening " + label + " on " + repo.Host
	if note != "" {
		msg += " (" + ref + "; " + note + ")"
	}
	writeJSON(w, fileURLView{URL: u, Kind: a.Kind, Host: repo.Host, Ref: ref, Path: repoPath, Message: msg})
}

// remoteFileRef chooses the ref to open on remote: the branch itself when
// remote has it (or no remote refs are fetched yet), its upstream branch on
// remote when it tracks another branch, the base branch when the local
// branch isn't pushed yet, or HEAD's full SHA when detached.
func (p *projectState) remoteFileRef(ctx context.Context, g *gitscm.Repo, st gitscm.Status, remote string) (ref, note, errMsg string) {
	if st.Branch == "" {
		sha, err := g.HeadSHA(ctx)
		if err != nil || sha == "" {
			return "", "", "no commits yet"
		}
		return sha, "", ""
	}
	if g.HasRef(ctx, "refs/remotes/"+remote+"/"+st.Branch) {
		return st.Branch, "", ""
	}
	if rest, ok := strings.CutPrefix(st.Upstream, remote+"/"); ok && rest != "" {
		return rest, "", ""
	}
	if base := p.baseBranch(); base != "" && g.HasRef(ctx, "refs/remotes/"+remote+"/"+base) {
		return base, st.Branch + " isn't pushed", ""
	}
	return st.Branch, "", ""
}

func parsePositiveInt(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
