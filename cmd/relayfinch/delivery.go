package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var httpFailure = regexp.MustCompile(`(?i)\b(?:status(?: code)?|http(?:/[0-9.]+)?)[: =]+(401|402|403|429)\b`)

func failureReason(s string) string {
	// Prefer the App Server status. Digits in ports and request IDs have no
	// bearing on the provider's response.
	var wire struct {
		CodexErrorInfo struct {
			HTTPConnectionFailed struct{ HTTPStatusCode int }
		}
		Message string
	}
	code := 0
	if json.Unmarshal([]byte(s), &wire) == nil {
		code = wire.CodexErrorInfo.HTTPConnectionFailed.HTTPStatusCode
		if wire.Message != "" {
			s = wire.Message
		}
	}
	if code == 0 {
		if m := httpFailure.FindStringSubmatch(s); m != nil {
			code, _ = strconv.Atoi(m[1])
		}
	}
	if reason := map[int]string{401: "auth", 402: "quota", 403: "eligibility", 429: "rate_limit"}[code]; reason != "" {
		return reason
	}
	s = strings.ToLower(s)
	for _, p := range [][2]string{{"quota", "quota"}, {"insufficient", "quota"}, {"network", "network"}, {"connect", "network"}, {"sending request", "network"}, {"stream disconnected", "network"}} {
		if strings.Contains(s, p[0]) {
			return p[1]
		}
	}
	return "tool_or_model"
}
func classify(s string) string {
	reason := failureReason(s)
	if reason != "tool_or_model" {
		setFlag("pause", reason)
	}
	return reason
}
func (t *task) deliver(raw string) {
	if secret := os.Getenv(key); secret != "" {
		raw = strings.ReplaceAll(raw, secret, "[redacted]")
	}
	check(os.WriteFile(filepath.Join(root, "deliveries", t.ID+".json"), []byte(raw), 0600))
	t.Delivery = "invalid"
	var d struct {
		Status, Summary string
		Files           []string `json:"changed_files"`
		Tests           []struct{ Command, Result string }
		Issues          []string
	}
	if json.Unmarshal([]byte(raw), &d) != nil || d.Status == "" || d.Summary == "" || d.Files == nil || d.Tests == nil || d.Issues == nil {
		return
	}
	for _, test := range d.Tests {
		if test.Command == "" || test.Result == "" {
			return
		}
	}
	t.Delivery = "valid"
	s := []rune(d.Summary)
	t.Summary = string(s[:min(400, len(s))])
}
