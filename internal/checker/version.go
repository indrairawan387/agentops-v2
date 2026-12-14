package checker

import "agentops-v2-spike/internal/hub"

// Version is the embedded checker semver (overridable via -ldflags -X).
var Version = "2.1.0"

const BinaryName = "agentops-checker"

func ValidateSemver(v string) (hub.Semver, error) {
	return hub.ParseSemver(v)
}
