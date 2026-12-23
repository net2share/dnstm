// Package version provides version information for dnstm.
package version

// Version and BuildTime are set at build time via ldflags.
var (
	Version   = "dev"
	BuildTime = "unknown"
)

// Major is this dnstm's major version, also in development builds. Update
// stays within it: a new major version needs its own upgrade path.
const Major = 0 // x-release-please-major

// Set sets the version and build time.
func Set(version, buildTime string) {
	Version = version
	BuildTime = buildTime
}
