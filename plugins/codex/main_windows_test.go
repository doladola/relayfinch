package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCredentialNotForwarded(t *testing.T) {
	t.Setenv("OPENCODE_API_KEY", "synthetic-adapter-secret")
	for _, entry := range programEnv() {
		if strings.HasPrefix(strings.ToUpper(entry), "OPENCODE_API_KEY=") {
			t.Fatal("adapter forwarded provider credential")
		}
	}
}

func TestNoReplay(t *testing.T) {
	for _, valid := range []bool{true, false} {
		var posts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				if valid {
					w.Header().Set("RelayFinch", "1")
					w.Write([]byte(`{"service":"relayfinch","protocol":1}`))
				}
				return
			}
			posts.Add(1)
			c, _, _ := w.(http.Hijacker).Hijack()
			c.Close()
		}))
		dir, err := canonical(".")
		if err != nil {
			t.Fatal(err)
		}
		a := adapter{dir, strings.TrimPrefix(srv.URL, "http://")}
		params := &mcp.CallToolParamsRaw{Name: "relayfinch_run", Meta: mcp.Meta{"threadId": "synthetic"}, Arguments: []byte(`{"request_id":"one","prompt":"fixture"}`)}
		_, err = a.call(context.Background(), &mcp.CallToolRequest{Params: params})
		srv.Close()
		if valid && (!errors.Is(err, unknown) || posts.Load() != 1) {
			t.Fatalf("lost receipt %v posts=%d", err, posts.Load())
		}
		if !valid && (!errors.Is(err, conflict) || posts.Load() != 0) {
			t.Fatalf("wrong service %v posts=%d", err, posts.Load())
		}
	}
}
