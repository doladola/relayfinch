package main

import "net/http"

const adapterPlatform = false

// No bundled Linux stdio adapter. Independent CLI commands remain available.
func trustedAdapter(*http.Request) bool { return false }
func trustedParent() bool               { return false }
