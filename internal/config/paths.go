// Package config resolves where the panel keeps its files.
package config

import (
	"os"
	"path/filepath"
)

// Paths are the directories the panel uses. In production they are fixed;
// in development (VPANEL_DEV_DIR set) everything lives under one directory.
type Paths struct {
	ConfDir string // root-only configuration, firewall ruleset, TLS material
	DataDir string // SQLite database, recycle bin, backups
	RunDir  string // unix socket
	LogDir  string
}

func Load() Paths {
	if base := os.Getenv("VPANEL_DEV_DIR"); base != "" && DevMode() {
		return Paths{
			ConfDir: filepath.Join(base, "etc"),
			DataDir: filepath.Join(base, "lib"),
			RunDir:  filepath.Join(base, "run"),
			LogDir:  filepath.Join(base, "log"),
		}
	}
	return Paths{
		ConfDir: "/etc/vpanel",
		DataDir: "/var/lib/vpanel",
		RunDir:  "/run/vpanel",
		LogDir:  "/var/log/vpanel",
	}
}

func (p Paths) DB() string       { return filepath.Join(p.DataDir, "panel.db") }
func (p Paths) Socket() string   { return filepath.Join(p.RunDir, "core.sock") }
func (p Paths) Firewall() string { return filepath.Join(p.ConfDir, "nftables.nft") }

// AppsDir is where Go projects live. In development it sits with the rest
// of the development state instead of /srv.
func (p Paths) AppsDir() string {
	if DevMode() {
		return filepath.Join(p.DataDir, "apps")
	}
	return "/srv/apps"
}

// WWWBase holds wwwroot/ (what the file manager and projects work in) and
// the recycle bin. In development it sits with the rest of the dev state.
func (p Paths) WWWBase() string {
	if DevMode() {
		return filepath.Join(p.DataDir, "www")
	}
	return "/www"
}

// AppEnvDir holds each project's environment file, root-only.
func (p Paths) AppEnvDir() string { return filepath.Join(p.ConfDir, "apps") }

// FirewallPending is a ruleset that is live but not yet confirmed.
func (p Paths) FirewallPending() string { return filepath.Join(p.ConfDir, "nftables.nft.pending") }

// DevMode relaxes transport security (plain HTTP on loopback, no peer
// credential check) so the panel can run on a developer machine. The core
// refuses to start in dev mode as root.
func DevMode() bool { return os.Getenv("VPANEL_DEV") == "1" }

// WebUser is the unprivileged account the web tier runs as.
const WebUser = "vpanel-web"
