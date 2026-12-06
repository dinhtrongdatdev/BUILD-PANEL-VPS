// Package version holds the build version, overridden at link time with
// -ldflags "-X vpanel/internal/version.Version=1.2.3".
package version

var Version = "0.1.0-dev"
