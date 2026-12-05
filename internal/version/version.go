// Package version holds the application version, the single source every
// layer reports (--version, welcome banner, User-Agent, transcript, MCP).
package version

// Version is the application version without a leading "v".
//
// Builds override it at link time from the git tag:
//
//	go build -ldflags "-X github.com/tunsuy/glaude/internal/version.Version=1.2.3"
//
// (make build and goreleaser do this). The literal below is the fallback for
// a plain "go build" / "go install"; keep it at the version being released.
var Version = "1.0.2"
