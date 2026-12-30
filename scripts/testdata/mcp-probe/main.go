// Standalone Windows ZIP fixture. No RelayFinch dependencies or external I/O.
package main

import (
	"bufio"
	"encoding/json"
	"os"
)

var proof string

type obj = map[string]any

func main() {
	in := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for in.Scan() {
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct {
				Name            string
				ProtocolVersion string
				Arguments       obj
			}
		}
		if json.Unmarshal(in.Bytes(), &req) != nil || req.ID == nil {
			continue
		}
		reply := obj{"jsonrpc": "2.0", "id": req.ID}
		switch req.Method {
		case "initialize":
			version := req.Params.ProtocolVersion
			switch version {
			case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
			default:
				version = "2025-11-25"
			}
			reply["result"] = obj{"protocolVersion": version, "capabilities": obj{"tools": obj{}},
				"serverInfo": obj{"name": "rf-mcp-probe", "version": "0.1.0"}}
		case "ping":
			reply["result"] = obj{}
		case "tools/list":
			reply["result"] = obj{"tools": []obj{{"name": "rf_zip_ping", "description": "Return this ZIP build's verification code.",
				"annotations": obj{"readOnlyHint": true, "openWorldHint": false},
				"inputSchema": obj{"type": "object", "properties": obj{}, "additionalProperties": false}}}}
		case "tools/call":
			if req.Params.Name != "rf_zip_ping" || len(req.Params.Arguments) != 0 {
				reply["error"] = obj{"code": -32602, "message": "Expected rf_zip_ping with no arguments"}
			} else {
				reply["result"] = obj{"content": []obj{{"type": "text", "text": "RF_MCP_OK " + proof}}}
			}
		default:
			reply["error"] = obj{"code": -32601, "message": "Method not found"}
		}
		if out.Encode(reply) != nil {
			return
		}
	}
}
