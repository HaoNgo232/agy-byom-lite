// Package version exposes the single source of truth for the application version.
package version

// Version is injected at release build time via:
//
//	-ldflags="-X agy-byom/internal/version.Version=1.5.0"
var Version = "1.5.0"

const (
	RepoOwner = "HaoNgo232"
	RepoName  = "agy-byom-lite"
	AssetName = "agy-byom-lite.exe"
)
