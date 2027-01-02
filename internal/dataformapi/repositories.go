package dataformapi

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// ListPermission is what Repositories needs on the project.
const ListPermission = "dataform.repositories.list"

// RepositoryGit is a repository as a project lists it, with the Git
// repository it is connected to.
type RepositoryGit struct {
	Repository
	// DisplayName is the name the console shows, "" when it has none of its
	// own.
	DisplayName string
	// URL is the connected Git repository's address, as somebody typed it:
	// "" when there is none, or when Google Cloud keeps it in Linked, a
	// connection xf doesn't read.
	URL    string
	Linked string
	// Branch is the one Dataform reads the repository from.
	Branch string
}

// gitRemote is gitRemoteSettings, read field by field so that one that isn't
// as documented loses only itself.
type gitRemote map[string]json.RawMessage

func (g gitRemote) text(field string) string {
	var s string
	_ = json.Unmarshal(g[field], &s)
	return strings.TrimSpace(s)
}

// Repositories lists the repositories of project in every location, by name,
// and the locations that didn't answer, whose repositories are missing.
func (c *Client) Repositories(ctx context.Context, project string) (repos []RepositoryGit, unreachable []string, err error) {
	token := ""
	for {
		u := fmt.Sprintf("projects/%s/locations/-/repositories?pageSize=1000", url.PathEscape(project))
		if token != "" {
			u += "&pageToken=" + url.QueryEscape(token)
		}
		var page struct {
			Repositories []struct {
				Name        string          `json:"name"`
				DisplayName string          `json:"displayName"`
				Git         json.RawMessage `json:"gitRemoteSettings"`
			} `json:"repositories"`
			Next        string   `json:"nextPageToken"`
			Unreachable []string `json:"unreachable"`
		}
		if err := c.call(ctx, http.MethodGet, u, nil, &page); err != nil {
			return nil, nil, err
		}
		for _, r := range page.Repositories {
			// projects/P/locations/L/repositories/NAME, where P may be the
			// project's number.
			p := strings.Split(r.Name, "/")
			if len(p) != 6 {
				continue
			}
			repo := RepositoryGit{Repository: Repository{Project: project, Location: p[3], Name: p[5]}, DisplayName: r.DisplayName}
			var g gitRemote
			if json.Unmarshal(r.Git, &g) == nil {
				repo.URL = g.text("url")
				repo.Branch = cmp.Or(g.text("defaultBranch"), g.text("effectiveDefaultBranch"))
				repo.Linked = cmp.Or(g.text("gitRepositoryLink"), g.text("accountConnector"))
			}
			repos = append(repos, repo)
		}
		for _, l := range page.Unreachable {
			// projects/P/locations/L, and a region's name alone elsewhere.
			if l = l[strings.LastIndex(l, "/")+1:]; l != "" && !slices.Contains(unreachable, l) {
				unreachable = append(unreachable, l)
			}
		}
		if page.Next == "" || page.Next == token {
			break
		}
		token = page.Next
	}
	slices.SortFunc(repos, func(a, b RepositoryGit) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Location, b.Location))
	})
	slices.Sort(unreachable)
	return repos, unreachable, nil
}

// PageURL is the repository's page in the Google Cloud console, where it is
// connected to Git.
func (r Repository) PageURL() string {
	return fmt.Sprintf("https://console.cloud.google.com/bigquery/dataform/locations/%s/repositories/%s/details/workspaces?project=%s",
		url.PathEscape(r.Location), url.PathEscape(r.Name), url.QueryEscape(r.Project))
}
