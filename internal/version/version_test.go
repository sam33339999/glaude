package version

import (
	"regexp"
	"testing"
)

// The fallback must be a plain semver so "glaude update" can compare it.
func TestVersion_IsSemver(t *testing.T) {
	if !regexp.MustCompile(`^\d+\.\d+\.\d+`).MatchString(Version) {
		t.Errorf("Version = %q, want it to start with MAJOR.MINOR.PATCH", Version)
	}
}
