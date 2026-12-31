package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"relayfinch/plugins/codex/localpeer"
)

const adapterPlatform = true

// Set from the adapter built alongside the portable CLI. Empty developer
// builds do not accept execution requests over HTTP.
var adapterSHA256 string

func trustedAdapter(r *http.Request) bool {
	local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	if !ok || err != nil || adapterSHA256 == "" {
		return false
	}
	path := localpeer.TCPImage(local.AddrPort(), remote)
	if path == "" {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return err == nil && hex.EncodeToString(h.Sum(nil)) == adapterSHA256
}

func trustedParent() bool {
	image := localpeer.Stdio()
	return image != "" && sameDir(image, exe)
}
