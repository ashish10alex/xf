package dataformapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/ashish10alex/xf/internal/backend/dataform"
)

// ReleaseConfig is a release configuration of a repository: what Dataform
// compiles for its scheduled runs, and with which overrides. Its fields are
// as the API's discovery document has them.
type ReleaseConfig struct {
	Name         string           `json:"name"`
	GitCommitish string           `json:"gitCommitish"`
	Disabled     bool             `json:"disabled"`
	Compilation  ReleaseOverrides `json:"codeCompilationConfig"`
}

// ID is the release configuration's name without its repository's.
func (r ReleaseConfig) ID() string { return r.Name[strings.LastIndex(r.Name, "/")+1:] }

// ReleaseOverrides are what a release configuration's codeCompilationConfig
// sets in place of the workflow settings; "" leaves them in force.
type ReleaseOverrides struct {
	DefaultDatabase, DefaultSchema, DefaultLocation, AssertionSchema string
	DatabaseSuffix, SchemaSuffix, TablePrefix                        string
	Vars                                                             map[string]string
	// Other are the fields it sets that xf doesn't know, or whose value
	// isn't the text the API documents, by the API's name.
	Other []string
}

// UnmarshalJSON reads each field on its own, so one that isn't as
// documented goes to Other and the rest are still read.
func (o *ReleaseOverrides) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*o = ReleaseOverrides{}
	fields := map[string]*string{
		"defaultDatabase": &o.DefaultDatabase, "defaultSchema": &o.DefaultSchema, "defaultLocation": &o.DefaultLocation,
		"assertionSchema": &o.AssertionSchema, "databaseSuffix": &o.DatabaseSuffix, "schemaSuffix": &o.SchemaSuffix,
		"tablePrefix": &o.TablePrefix,
	}
	for name, v := range raw {
		switch field := fields[name]; {
		case name == "lineageEnabled": // output only: no override
		case field != nil:
			if json.Unmarshal(v, field) != nil {
				o.Other = append(o.Other, name)
			}
		case name == "vars":
			var vars map[string]json.RawMessage
			if json.Unmarshal(v, &vars) != nil {
				o.Other = append(o.Other, name)
				continue
			}
			for k, v := range vars {
				var s string
				if json.Unmarshal(v, &s) != nil {
					o.Other = append(o.Other, "vars."+k)
					continue
				}
				if o.Vars == nil {
					o.Vars = map[string]string{}
				}
				o.Vars[k] = s
			}
		case !slices.Contains([]string{"null", `""`, "{}", "[]", "false"}, string(v)):
			o.Other = append(o.Other, name)
		}
	}
	slices.Sort(o.Other)
	return nil
}

// CompilerOptions are the `dataform compile` flags that do what o does, as
// prodCompilerOptions holds them; "" when o sets nothing. noFlag names what
// o sets that no flag can say.
func (o ReleaseOverrides) CompilerOptions() (options string, noFlag []string) {
	var args []string
	noFlag = slices.Clone(o.Other)
	add := func(name, flag, value string) {
		switch {
		case value == "":
		case strings.ContainsFunc(value, unicode.IsControl):
			noFlag = append(noFlag, name)
		default:
			args = append(args, flag+"="+value)
		}
	}
	add("defaultDatabase", "--default-database", o.DefaultDatabase)
	add("defaultSchema", "--default-schema", o.DefaultSchema)
	add("defaultLocation", "--default-location", o.DefaultLocation)
	add("assertionSchema", "--assertion-schema", o.AssertionSchema)
	add("databaseSuffix", "--database-suffix", o.DatabaseSuffix)
	add("schemaSuffix", "--schema-suffix", o.SchemaSuffix)
	add("tablePrefix", "--table-prefix", o.TablePrefix)
	// The CLI splits --vars on every comma, and each var on =, with no way
	// to escape either.
	var vars []string
	for _, k := range slices.Sorted(maps.Keys(o.Vars)) {
		if k == "" || strings.ContainsAny(k+o.Vars[k], ",=") || strings.ContainsFunc(k+o.Vars[k], unicode.IsControl) {
			noFlag = append(noFlag, "vars."+k)
			continue
		}
		vars = append(vars, k+"="+o.Vars[k])
	}
	if len(vars) > 0 {
		args = append(args, "--vars="+strings.Join(vars, ","))
	}
	return dataform.JoinOptions(args), noFlag
}

// ReleaseConfigs lists the repository's release configurations, following
// every page.
func (c *Client) ReleaseConfigs(ctx context.Context, repo Repository) ([]ReleaseConfig, error) {
	var all []ReleaseConfig
	token := ""
	for {
		u := repo.path() + "/releaseConfigs?pageSize=1000"
		if token != "" {
			u += "&pageToken=" + url.QueryEscape(token)
		}
		var page struct {
			Configs []ReleaseConfig `json:"releaseConfigs"`
			Next    string          `json:"nextPageToken"`
		}
		if err := c.call(ctx, http.MethodGet, u, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Configs...)
		if page.Next == "" {
			return all, nil
		}
		token = page.Next
	}
}

// ProdRelease is a release configuration as a suggestion for
// prodCompilerOptions.
type ProdRelease struct {
	Name         string `json:"name"`
	GitCommitish string `json:"gitCommitish,omitempty"`
	// Options are its overrides as prodCompilerOptions; "" when it builds
	// the default targets.
	Options string `json:"options"`
	// NoFlag are the overrides Options leave out: dataform compile has no
	// flag for them.
	NoFlag []string `json:"noFlag,omitempty"`
}

// ProdReleases are the repository's release configurations that aren't
// disabled, by name, and the names of those that are.
func (c *Client) ProdReleases(ctx context.Context, repo Repository) (releases []ProdRelease, disabled []string, err error) {
	configs, err := c.ReleaseConfigs(ctx, repo)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range configs {
		if r.Disabled {
			disabled = append(disabled, r.ID())
			continue
		}
		options, noFlag := r.Compilation.CompilerOptions()
		releases = append(releases, ProdRelease{Name: r.ID(), GitCommitish: r.GitCommitish, Options: options, NoFlag: noFlag})
	}
	slices.SortFunc(releases, func(a, b ProdRelease) int { return strings.Compare(a.Name, b.Name) })
	slices.Sort(disabled)
	return releases, disabled, nil
}

// repositoryLocations lists the locations of project that have a repository
// named name, with one listing of every location.
func (c *Client) repositoryLocations(ctx context.Context, project, name string) ([]string, error) {
	var found []string
	token := ""
	for {
		u := fmt.Sprintf("projects/%s/locations/-/repositories?pageSize=1000", url.PathEscape(project))
		if token != "" {
			u += "&pageToken=" + url.QueryEscape(token)
		}
		var page struct {
			Repositories []struct {
				Name string `json:"name"`
			} `json:"repositories"`
			Next        string   `json:"nextPageToken"`
			Unreachable []string `json:"unreachable"`
		}
		if err := c.call(ctx, http.MethodGet, u, nil, &page); err != nil {
			return nil, err
		}
		if len(page.Unreachable) > 0 {
			return nil, errors.New("locations not reached: " + strings.Join(page.Unreachable, ", "))
		}
		for _, r := range page.Repositories {
			// projects/P/locations/L/repositories/NAME
			if p := strings.Split(r.Name, "/"); len(p) == 6 && p[5] == name {
				found = append(found, p[3])
			}
		}
		if page.Next == "" {
			slices.Sort(found)
			return found, nil
		}
		token = page.Next
	}
}
