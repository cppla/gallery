package gallery

import (
	_ "embed"
	"runtime/debug"
	"strings"
)

//go:embed version.txt
var releaseVersion string

var Version = strings.TrimSpace(releaseVersion)
var Revision = "unknown"
var BuildTime = "unknown"

// Build flags take precedence; plain native builds can still report Go's VCS
// metadata. Unknown values stay explicit rather than inventing a revision.
func SetBuildInfo(version, revision, built string) {
	if version != "" {
		Version = version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		dirty := false
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				Revision = setting.Value
			case "vcs.modified":
				dirty = setting.Value == "true"
			}
		}
		if dirty && Revision != "unknown" {
			Revision += "-dirty"
		}
	}
	if revision != "" {
		Revision = revision
	}
	if built != "" {
		BuildTime = built
	}
}
