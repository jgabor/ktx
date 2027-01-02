// Package opencode holds the published server plugin for the benchmarks, which
// compare it with their image and keep it with their results. ktx never
// installs or generates a plugin from it.
package opencode

import _ "embed"

// ServerPlugin is server.ts.
//
//go:embed server.ts
var ServerPlugin []byte
