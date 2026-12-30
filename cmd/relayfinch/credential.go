package main

import (
	"os"
	"strings"
)

// Resolve only in short-lived commands. Never cache a persistent key in the service.
func resolveCredential(process string, read func(string) (string, error)) (string, string) {
	if strings.TrimSpace(process) != "" {
		return process, "process"
	}
	for _, source := range []string{"user", "machine"} {
		value, err := read(source)
		// Never silently switch accounts on a read failure.
		if err != nil {
			return "", "read_error"
		}
		if strings.TrimSpace(value) != "" {
			return value, source
		}
	}
	return "", "missing"
}

func prepareCredential() string {
	value, source := resolveCredential(os.Getenv(key), persistentCredential)
	if source != "process" {
		check(os.Setenv(key, value))
	}
	return source
}
