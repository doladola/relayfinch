package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// Exercise Windows TCP ownership with the test process as the synthetic
// adapter. The same request must fail with a different pinned build.
func TestUpstreamWindowsPeer(t *testing.T) {
	old := adapterSHA256
	defer func() { adapterSHA256 = old }()
	hash := programHash(must(os.Executable()))
	for _, tc := range []struct {
		pin     string
		allowed bool
	}{{hash, true}, {strings.Repeat("0", 64), false}} {
		adapterSHA256 = tc.pin
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !trustedAdapter(r) {
				w.WriteHeader(403)
			}
		}))
		resp := must(server.Client().Get(server.URL))
		resp.Body.Close()
		server.Close()
		if (resp.StatusCode == 200) != tc.allowed {
			t.Fatalf("peer status %d", resp.StatusCode)
		}
	}
}
