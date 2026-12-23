// Standalone distribution probe. No RelayFinch state, credentials or worker.
package main

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var version string

type observation struct {
	Version  string `json:"version"`
	CWD      string `json:"cwd"`
	Dispatch bool   `json:"dispatch_enabled"`
}

func probe(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, observation, error) {
	result := observation{Version: version, CWD: "other"}
	exe, err := os.Executable()
	if err != nil {
		return nil, result, err
	}
	cwd, err := os.Stat(".")
	if err != nil {
		return nil, result, err
	}
	bin := filepath.Dir(exe)
	for label, dir := range map[string]string{"bin": bin, "plugin-root": filepath.Dir(bin)} {
		if info, err := os.Stat(dir); err == nil && os.SameFile(cwd, info) {
			result.CWD = label
		}
	}
	return nil, result, nil
}

func main() {
	server := mcp.NewServer(&mcp.Implementation{Name: "relayfinch-lab", Version: version}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "relayfinch_lab_probe",
		Description: "Report test build and working directory category without paths.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(bool)}}, probe)
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}
