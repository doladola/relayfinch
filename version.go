package relayfinch

import (
	_ "embed"
	"encoding/json"
)

//go:embed plugin/plugin.json
var manifest []byte

// Version is fixed at build time, including for ordinary go build and go test.
func Version() string {
	var plugin struct{ Version string }
	if json.Unmarshal(manifest, &plugin) != nil || plugin.Version == "" {
		panic("invalid embedded plugin manifest")
	}
	return plugin.Version
}
