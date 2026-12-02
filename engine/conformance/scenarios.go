// Package conformance holds the conformance scenarios every Nexalware AgentOS SDK must pass;
// see README.md for the runner protocol.
package conformance

import "embed"

// Scenarios are the built-in scenario files.
//
//go:embed scenarios/*.json
var Scenarios embed.FS
