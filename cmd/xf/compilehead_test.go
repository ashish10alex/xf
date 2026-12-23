package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/changes"
	"github.com/ashish10alex/xf/internal/engine"
	"github.com/ashish10alex/xf/internal/project"
	"github.com/ashish10alex/xf/internal/remote"
	"github.com/ashish10alex/xf/internal/testutil"
)

func TestCompileHead(t *testing.T) {
	path := testutil.SocketPath(t)
	ln, err := remote.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var compiles atomic.Int32
	eng := engine.New(engine.Config{Compile: func(context.Context) (*project.Graph, error) {
		compiles.Add(1)
		return &project.Graph{JSON: []byte(`{"tables":[]}`)}, nil
	}})
	_ = eng.Start(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = remote.Serve(ctx, ln, remote.ServerConfig{Root: "proj", Engine: eng, Grace: time.Minute})
	}()
	t.Cleanup(func() { cancel(); <-done })
	<-eng.FirstCompile()

	client, err := remote.Connect(ctx, remote.ClientConfig{Dial: remote.Dialer(path, func() error { return nil }), Parse: dataform.ParseCompileJSON})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	wait, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	for _, tt := range []struct {
		head changes.Head
		want int32
	}{{changes.HeadPushed, 1}, {changes.HeadWorktree, 2}} {
		if err := compileHead(wait, client, tt.head, "xf cost"); err != nil || compiles.Load() != tt.want {
			t.Errorf("%s: %d compiles, want %d; err %v", tt.head, compiles.Load(), tt.want, err)
		}
	}
}
