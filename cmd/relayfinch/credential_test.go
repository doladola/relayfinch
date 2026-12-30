package main

import (
	"errors"
	"testing"
)

func TestCredentialPrecedence(t *testing.T) {
	for _, tc := range []struct {
		process, user, machine, fail, want, source string
		reads                                      int
	}{
		{"p", "u", "m", "", "p", "process", 0},
		{" ", "u", "m", "", "u", "user", 1},
		{"", " ", "m", "", "m", "machine", 2},
		{"", "", "", "", "", "missing", 2},
		{"", "", "m", "user", "", "read_error", 1},
		{"", "", "", "machine", "", "read_error", 2},
	} {
		calls := 0
		value, source := resolveCredential(tc.process, func(scope string) (string, error) {
			calls++
			if tc.fail == scope {
				return "", errors.New("synthetic error")
			}
			if scope == "user" {
				return tc.user, nil
			}
			if scope != "machine" {
				t.Fatal("unknown scope")
			}
			return tc.machine, nil
		})
		if value != tc.want || source != tc.source || calls != tc.reads {
			t.Errorf("expected %s, got %s after %d reads", tc.source, source, calls)
		}
	}
}
