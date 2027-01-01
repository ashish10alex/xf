package dataformapi

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/ashish10alex/xf/internal/backend/dataform"
)

const releasesPath = repoPath + "/releaseConfigs?pageSize=1000"

func TestProdReleases(t *testing.T) {
	c := apiServer(t, map[string]func(map[string]any) (int, string){
		"GET " + releasesPath: func(map[string]any) (int, string) {
			return 200, `{"releaseConfigs":[
				{"name":"projects/proj/locations/europe-west2/repositories/shop/releaseConfigs/staging","gitCommitish":"develop","codeCompilationConfig":{"defaultDatabase":"acme-stg"}},
				{"name":"projects/proj/locations/europe-west2/repositories/shop/releaseConfigs/old","gitCommitish":"main","disabled":true}],
				"nextPageToken":"p/2"}`
		},
		"GET " + releasesPath + "&pageToken=p%2F2": func(map[string]any) (int, string) {
			return 200, `{"releaseConfigs":[
				{"name":"projects/proj/locations/europe-west2/repositories/shop/releaseConfigs/production","gitCommitish":"main","cronSchedule":"0 1 * * *",
				 "codeCompilationConfig":{"defaultDatabase":"acme-prod","vars":{"env":"prod"},"builtinAssertionNamePrefix":"chk"}},
				{"name":"projects/proj/locations/europe-west2/repositories/shop/releaseConfigs/plain","gitCommitish":"main"}]}`
		},
	})
	got, disabled, err := c.ProdReleases(context.Background(), testRepo)
	want := []ProdRelease{
		{Name: "plain", GitCommitish: "main"},
		{Name: "production", GitCommitish: "main", Options: "--default-database=acme-prod --vars=env=prod", NoFlag: []string{"builtinAssertionNamePrefix"}},
		{Name: "staging", GitCommitish: "develop", Options: "--default-database=acme-stg"},
	}
	if err != nil || !reflect.DeepEqual(got, want) || !slices.Equal(disabled, []string{"old"}) {
		t.Errorf("releases %+v, disabled %q, %v", got, disabled, err)
	}
}

func TestProdReleasesNoneAndDenied(t *testing.T) {
	status, body := 200, `{}`
	c := apiServer(t, map[string]func(map[string]any) (int, string){
		"GET " + releasesPath: func(map[string]any) (int, string) { return status, body },
	})
	if got, disabled, err := c.ProdReleases(context.Background(), testRepo); err != nil || len(got)+len(disabled) != 0 {
		t.Errorf("none: %+v %q %v", got, disabled, err)
	}
	status, body = 403, `{"error":{"message":"denied"}}`
	var apiErr *APIError
	if _, _, err := c.ProdReleases(context.Background(), testRepo); !errors.As(err, &apiErr) || apiErr.Status != 403 {
		t.Errorf("denied: %v", err)
	}
}

// Every field as flags, which the parser of prodCompilerOptions reads back
// as the arguments meant.
func TestReleaseOverridesAsCompilerOptions(t *testing.T) {
	for _, c := range []struct {
		name, config string
		args         []string
		noFlag       []string
	}{
		{"nothing set", `{}`, nil, nil},
		{"empty values", `{"defaultDatabase":"","vars":{},"pipelineConfig":null,"lineageEnabled":true}`, nil, nil},
		{"every field", `{"defaultDatabase":"acme-prod","defaultSchema":"core","defaultLocation":"EU","assertionSchema":"qa",
			"databaseSuffix":"d","schemaSuffix":"s","tablePrefix":"t","vars":{"b":"2","a":"1"}}`,
			[]string{"--default-database=acme-prod", "--default-schema=core", "--default-location=EU", "--assertion-schema=qa",
				"--database-suffix=d", "--schema-suffix=s", "--table-prefix=t", "--vars=a=1,b=2"}, nil},
		{"spaces and quotes", `{"vars":{"who":"it's \"me\" here","$x":"a;b"}}`, []string{`--vars=$x=a;b,who=it's "me" here`}, nil},
		{"vars the CLI would cut", `{"vars":{"list":"a,b","expr":"x=1","ok":"y"}}`, []string{"--vars=ok=y"}, []string{"vars.expr", "vars.list"}},
		{"no flag for it", `{"pipelineConfig":{"path":"x"},"builtinAssertionNamePrefix":"p","schemaSuffix":"s"}`, []string{"--schema-suffix=s"},
			[]string{"builtinAssertionNamePrefix", "pipelineConfig"}},
		{"not as documented", `{"defaultDatabase":{"id":"x"},"vars":{"n":1,"s":"1"},"tablePrefix":"t"}`, []string{"--table-prefix=t", "--vars=s=1"},
			[]string{"defaultDatabase", "vars.n"}},
		{"a line break", `{"defaultSchema":"a\nb"}`, nil, []string{"defaultSchema"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var o ReleaseOverrides
			if err := json.Unmarshal([]byte(c.config), &o); err != nil {
				t.Fatal(err)
			}
			options, noFlag := o.CompilerOptions()
			args, err := dataform.SplitOptions(options)
			if err != nil || !slices.Equal(args, c.args) {
				t.Errorf("options %s read as %q, %v, want %q", options, args, err, c.args)
			}
			if !slices.Equal(noFlag, c.noFlag) {
				t.Errorf("no flag for %q, want %q", noFlag, c.noFlag)
			}
		})
	}
}

func TestFindRepositoryListsEveryLocationAtOnce(t *testing.T) {
	c := apiServer(t, map[string]func(map[string]any) (int, string){
		"GET /v1beta1/projects/proj/locations/-/repositories?pageSize=1000": func(map[string]any) (int, string) {
			return 200, `{"repositories":[{"name":"projects/proj/locations/us-central1/repositories/shop2"},
				{"name":"projects/proj/locations/us-central1/repositories/shop"}],"nextPageToken":"p2"}`
		},
		"GET /v1beta1/projects/proj/locations/-/repositories?pageSize=1000&pageToken=p2": func(map[string]any) (int, string) {
			return 200, `{"repositories":[{"name":"projects/proj/locations/europe-west2/repositories/shop"}]}`
		},
	})
	ctx := context.Background()
	if got, err := c.FindRepository(ctx, "proj", "shop"); err != nil || !slices.Equal(got, []string{"europe-west2", "us-central1"}) {
		t.Errorf("FindRepository = %v, %v", got, err)
	}
	if got, err := c.FindRepository(ctx, "proj", "none"); err != nil || len(got) != 0 {
		t.Errorf("a name no location has = %v, %v", got, err)
	}
}
