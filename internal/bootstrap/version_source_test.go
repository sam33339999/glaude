package bootstrap

import (
	"testing"

	"github.com/tunsuy/glaude/internal/version"
)

// The binary has one version: --version, the transcript, MCP serverInfo and
// "glaude update" must all report internal/version, which the build injects.
func TestAppVersion_FollowsVersionPackage(t *testing.T) {
	if appVersion != version.Version {
		t.Errorf("appVersion = %q, want version.Version %q", appVersion, version.Version)
	}
}
