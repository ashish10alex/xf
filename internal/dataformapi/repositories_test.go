package dataformapi

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
)

const reposPath = "/v1beta1/projects/proj/locations/-/repositories?pageSize=1000"

func TestRepositories(t *testing.T) {
	c := apiServer(t, map[string]func(map[string]any) (int, string){
		"GET " + reposPath: func(map[string]any) (int, string) {
			return 200, `{"repositories":[
				{"name":"projects/123/locations/us-central1/repositories/sandbox"},
				{"name":"projects/123/locations/europe-west2/repositories/orders","displayName":"Orders","newField":{"a":1},
				 "gitRemoteSettings":{"url":" https://github.com/acme/orders.git ","defaultBranch":"prod","effectiveDefaultBranch":"prod","tokenStatus":7}},
				{"name":"odd"}],"nextPageToken":"p/2","unreachable":["projects/proj/locations/asia-east1"]}`
		},
		"GET " + reposPath + "&pageToken=p%2F2": func(map[string]any) (int, string) {
			return 200, `{"repositories":[
				{"name":"projects/123/locations/europe-west2/repositories/linked","gitRemoteSettings":{"gitRepositoryLink":"projects/p/locations/l/connections/c/gitRepositoryLinks/r"}},
				{"name":"projects/123/locations/europe-west2/repositories/strange","gitRemoteSettings":{"url":{"not":"text"},"effectiveDefaultBranch":"main"}},
				{"name":"projects/123/locations/europe-west2/repositories/worse","gitRemoteSettings":"text"}],
				"unreachable":["projects/proj/locations/asia-east1","us-west1"]}`
		},
	})
	repos, unreachable, err := c.Repositories(context.Background(), "proj")
	at := func(location, name string) Repository {
		return Repository{Project: "proj", Location: location, Name: name}
	}
	want := []RepositoryGit{
		{Repository: at("europe-west2", "linked"), Linked: "projects/p/locations/l/connections/c/gitRepositoryLinks/r"},
		{Repository: at("europe-west2", "orders"), DisplayName: "Orders", URL: "https://github.com/acme/orders.git", Branch: "prod"},
		{Repository: at("us-central1", "sandbox")},
		{Repository: at("europe-west2", "strange"), Branch: "main"},
		{Repository: at("europe-west2", "worse")},
	}
	if err != nil || !reflect.DeepEqual(repos, want) || !slices.Equal(unreachable, []string{"asia-east1", "us-west1"}) {
		t.Errorf("repositories = %+v, %q, %v", repos, unreachable, err)
	}
}

func TestRepositoriesErrorReason(t *testing.T) {
	c := apiServer(t, map[string]func(map[string]any) (int, string){
		"GET " + reposPath: func(map[string]any) (int, string) {
			return 403, `{"error":{"code":403,"message":"Dataform API has not been used","status":"PERMISSION_DENIED","details":[
				{"@type":"type.googleapis.com/google.rpc.Help","links":[{"url":"x"}]},
				{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"SERVICE_DISABLED","metadata":{"consumer":"projects/123","service":"dataform.googleapis.com"}}]}}`
		},
	})
	_, _, err := c.Repositories(context.Background(), "proj")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Reason != ReasonServiceDisabled || apiErr.Consumer != "projects/123" {
		t.Errorf("error = %+v", err)
	}
}
