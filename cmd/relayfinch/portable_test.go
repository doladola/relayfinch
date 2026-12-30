package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPortableStop(t *testing.T) {
	coreFixture(t)
	initCoreDir()
	s := &portableService{stop: make(chan struct{}), since: time.Now().Add(-11 * time.Minute), active: 1}
	if s.tryStop(false) || s.tryStop(true) {
		t.Fatal("in-flight call interrupted")
	}
	s.active = 0
	s.since = time.Now().Add(-9 * time.Minute)
	if s.tryStop(true) {
		t.Fatal("early expiry")
	}
	s.since = time.Now().Add(-11 * time.Minute)
	if !s.tryStop(true) || s.tryStop(true) {
		t.Fatal("idle transition")
	}
}
func TestPortableRejectForeignOrigin(t *testing.T) {
	coreFixture(t)
	svc := &portableService{stop: make(chan struct{})}
	server := httptest.NewServer(svc)
	defer server.Close()
	for _, p := range []string{"/v1/stop", "/v1/call"} {
		req := must(http.NewRequest("POST", server.URL+p, strings.NewReader("{}")))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://example.invalid")
		resp := must(server.Client().Do(req))
		resp.Body.Close()
		if resp.StatusCode != 403 {
			t.Fatal(resp.StatusCode)
		}
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("rejected request wrote state")
	}
}
