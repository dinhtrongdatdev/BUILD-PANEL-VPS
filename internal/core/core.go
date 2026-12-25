// Package core is the privileged half of the panel. It runs as root, does
// not listen on the network, and only acts on typed RPC calls arriving over
// its unix socket. Every privileged method requires a session ticket that
// this package itself issued after checking the password and 2FA code, so a
// bug in the internet-facing web tier cannot reach root on its own.
package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"time"

	"vpanel/internal/acme"
	"vpanel/internal/audit"
	"vpanel/internal/auth"
	"vpanel/internal/config"
	"vpanel/internal/execx"
	"vpanel/internal/files"
	"vpanel/internal/firewall"
	"vpanel/internal/goapp"
	"vpanel/internal/jobs"
	"vpanel/internal/mariadb"
	"vpanel/internal/nginx"
	"vpanel/internal/nodert"
	"vpanel/internal/phprt"
	"vpanel/internal/pma"
	"vpanel/internal/pyrt"
	"vpanel/internal/redisd"
	"vpanel/internal/rpc"
	"vpanel/internal/store"
	"vpanel/internal/sysinfo"
	"vpanel/internal/traffic"
	"vpanel/internal/tuner"
	"vpanel/internal/version"
)

// Session lifetimes.
const (
	pendingTTL  = 10 * time.Minute // password accepted, 2FA not yet done
	sessionTTL  = 12 * time.Hour   // absolute lifetime of a full session
	elevateTTL  = 15 * time.Minute // how long a 2FA re-check unlocks sensitive actions
	defaultIdle = 30 * time.Minute
)

type Core struct {
	paths   config.Paths
	db      *store.DB
	audit   *audit.Log
	run     *execx.Runner
	fw      *firewall.Manager
	sampler *sysinfo.Sampler
	log     *slog.Logger
	dev     bool
	now     func() time.Time

	mu    sync.RWMutex
	argon auth.Params
	idle  time.Duration
	// stepUp: sensitive actions ask for the 2FA code again even though the
	// session is fully signed in. Off unless the administrator turns it on.
	stepUp bool
	plan   tuner.Plan
	hw     tuner.Hardware
	planMu sync.Mutex // one change of the alert plan at a time

	svcMu    sync.Mutex
	svcCache []sysinfo.Service
	svcAt    time.Time

	stmtSession *sql.Stmt
	banCap      *rateCap
	apps        *goapp.Manager
	py          *pyrt.Manager
	node        *nodert.Manager
	traffic     *traffic.Tracker
	follow      *traffic.Follower // used by watchTraffic only
	rate        rateHits
	usual       usualCache
	blocks      blockState
	push        cfPush
	guard       guardState
	php         *phprt.Manager
	pmaFiles    *pma.Manager
	jobs        *jobs.Manager
	maria       *mariadb.Manager
	redis       *redisd.Manager
	fs          *files.Manager
	mon         *monitor
	web         *nginx.Manager
	sys         *sysPlan
	acme        *acme.Manager
	upd         *updater
	tasks       *taskRunner
	term        *termManager
	projMu      sync.Mutex // serialises changes to projects

	// obtainHook, when set, replaces the CA for customers' certificates
	// (tests).
	obtainHook func(ctx context.Context, domains []string, email, replaces string) (*acme.Issued, error)
	// decoy holds the cost parameters of the stored password hash; the
	// unknown-user decoy check is made to cost exactly the same.
	decoy auth.Params
	// hostname is read once: asking the OS on every request is a syscall
	// (or a file read) for a value that almost never changes.
	hostname string
	// secrets seals the passwords the panel keeps to show again.
	secrets secretKey
	// cacheMB remembers how large each website's page cache is.
	cacheMB cacheSizes
	// uploads is what the last look at each PHP website's upload folders found.
	uploads uploadScans
	cf      cfWatch
	alerts  alertsState
	sites   siteChecks
	watch   watchState
	ai      aiState
}

// NewRunner returns the command runner with every program the core may start.
func NewRunner() *execx.Runner {
	return execx.New(append([]string{"nft", "systemctl", "systemd-run", "sshd", "ss", "sysctl",
		"useradd", "userdel", "usermod", "groupdel", "ufw", "swapon", "mkswap", "fallocate", "journalctl",
		"apt-get", "apt-cache", "dpkg-query", "gpg", "chown", "mariadb", "mariadb-dump", "mariadb-upgrade",
		"passwd", "chpasswd", "nginx", "timedatectl", "systemd-detect-virt"}, phprt.Programs()...)...)
}

// New builds a Core on an open database.
func New(ctx context.Context, paths config.Paths, db *store.DB, log *slog.Logger, dev bool) (*Core, error) {
	run := NewRunner()
	if dev {
		// Development mode (and every test) runs with an empty allowlist: it
		// must never reach into the host's firewall or service manager, even
		// on a machine where nft and systemctl exist.
		run = execx.New()
	}
	c := &Core{
		paths:   paths,
		db:      db,
		audit:   audit.New(db.DB),
		run:     run,
		fw:      firewall.NewManager(run, paths),
		sampler: sysinfo.NewSampler(),
		log:     log,
		dev:     dev,
		now:     time.Now,
		idle:    defaultIdle,
		// At most a burst of 30 bans, then one every two seconds.
		banCap: &rateCap{rate: 0.5, burst: 30},
		mon:    newMonitor(),
		upd:    newUpdater(),
		sys:    &sysPlan{},
		tasks:  newTaskRunner(ctx),
		term:   newTermManager(dev),
	}
	fsm, err := files.New(paths.WWWBase(), !dev)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", paths.WWWBase(), err)
	}
	c.fs = fsm
	// In development nothing is created in the system: no accounts, no
	// units; only files under the development directory.
	c.apps = goapp.NewManager(run, fsm, paths.AppEnvDir(), runtime.GOARCH, dev)
	c.py = pyrt.New(run, runtime.GOARCH, dev)
	c.node = nodert.New(run, runtime.GOARCH, dev)
	c.traffic, c.follow = traffic.NewTracker(), traffic.NewFollower()
	c.blocks.kick = make(chan struct{}, 1)
	c.push.kick = make(chan struct{}, 1)
	c.guard.cap = rateCap{rate: 5, burst: 200}
	c.rate.hits = map[string]*rateHit{}
	c.php = phprt.New(run, dev)
	c.pmaFiles = pma.New()
	c.jobs = jobs.New(ctx, log)
	c.maria = mariadb.NewManager(run, filepath.Join(paths.DataDir, "backups", "mariadb"))
	c.redis = redisd.NewManager(run)
	c.web = nginx.NewManager(run, dev)
	c.acme = acme.New(filepath.Join(paths.ConfDir, "acme"), nginx.ACMERoot, "vpanel/"+version.Version)
	if err := c.reload(ctx); err != nil {
		return nil, err
	}
	if c.stmtSession, err = db.PrepareContext(ctx,
		`SELECT s.pub_id, s.user_id, u.username, s.stage, s.ip, s.last_seen, s.expires_at, s.elevated_until
		 FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.hash = ?`); err != nil {
		return nil, err
	}
	c.hostname, _ = os.Hostname()
	// Pay for the unknown-user decoy hash now rather than on the first login.
	c.refreshDecoy(ctx)
	auth.WarmDummy(c.decoyParams())
	return c, nil
}

// Close releases what New opened.
func (c *Core) Close() error { return c.fs.Close() }

// reload refreshes the values cached from the settings table.
func (c *Core) reload(ctx context.Context) error {
	plan, err := RefreshPlan(ctx, c.db)
	if err != nil {
		return err
	}
	var hw tuner.Hardware
	if _, err := c.db.SettingJSON(ctx, store.KeyHardware, &hw); err != nil {
		return err
	}
	idle := defaultIdle
	if v, ok, err := c.db.Setting(ctx, store.KeySessionIdle); err != nil {
		return err
	} else if ok {
		if n, err := strconv.Atoi(v); err == nil && n >= 60 {
			idle = time.Duration(n) * time.Second
		}
	}
	stepUp, _, err := c.db.Setting(ctx, store.KeyStepUp)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.plan, c.hw, c.argon, c.idle = plan, hw, argonParams(plan), idle
	c.stepUp = stepUp == "1"
	c.mu.Unlock()
	return nil
}

// stepUpOn reports whether sensitive actions need the 2FA re-check.
func (c *Core) stepUpOn() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.stepUp
}

func (c *Core) argonParams() auth.Params {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.argon
}

// refreshDecoy reads the cost parameters of the administrator's stored hash.
func (c *Core) refreshDecoy(ctx context.Context) {
	p := c.argonParams()
	var hash string
	if err := c.db.QueryRowContext(ctx, "SELECT pass_hash FROM users ORDER BY id LIMIT 1").Scan(&hash); err == nil {
		if hp, err := auth.ParamsOf(hash); err == nil {
			p = hp
		}
	}
	c.mu.Lock()
	c.decoy = p
	c.mu.Unlock()
}

func (c *Core) decoyParams() auth.Params {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.decoy
}

func (c *Core) idleTimeout() time.Duration {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.idle
}

// Run is the entry point of `vpanel core`.
func Run(ctx context.Context, log *slog.Logger) error {
	paths := config.Load()
	dev := config.DevMode()
	euid := os.Geteuid()
	if dev && euid == 0 {
		return errors.New("refusing to run in development mode as root")
	}
	if !dev && euid != 0 {
		return errors.New("vpanel core must run as root")
	}

	db, err := store.Open(paths.DB())
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()

	if dev {
		res, err := Bootstrap(ctx, db, BootstrapOptions{Port: 8787, Entrance: "devdevdev"})
		if err != nil {
			return err
		}
		if res.Password != "" {
			log.Info("development account created", "username", res.Username, "password", res.Password)
		}
	} else if _, ok, err := db.Setting(ctx, store.KeySetupVersion); err != nil {
		return err
	} else if !ok {
		return errors.New("panel is not set up yet: run `vpanel setup` first")
	}

	c, err := New(ctx, paths, db, log, dev)
	if err != nil {
		return err
	}
	defer c.Close()

	webUID := -1
	if !dev {
		u, err := user.Lookup(config.WebUser)
		if err != nil {
			return fmt.Errorf("account %s is missing: %w", config.WebUser, err)
		}
		webUID, _ = strconv.Atoi(u.Uid)
		gid, _ := strconv.Atoi(u.Gid)
		// The socket directory is root-owned; the web tier may enter it but
		// not list or create anything.
		if err := os.MkdirAll(paths.RunDir, 0o750); err != nil {
			return err
		}
		if err := os.Chown(paths.RunDir, 0, gid); err != nil {
			return err
		}
		if err := os.Chmod(paths.RunDir, 0o750); err != nil {
			return err
		}
	} else if err := os.MkdirAll(paths.RunDir, 0o700); err != nil {
		return err
	}

	l, err := rpc.Listen(paths.Socket(), webUID)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", paths.Socket(), err)
	}

	go c.sampler.Run(ctx)
	go c.janitor(ctx)
	// The daily dump of every database became a task in 0.13.
	c.ensureDefaultBackupTask(ctx)
	go c.runTasks(ctx)
	go c.stopPausedPHP(ctx)
	go c.watchHealth(ctx)
	go c.watchAlerts(ctx)
	go c.watchSites(ctx)
	go c.watchUploads(ctx)
	go c.watchClock(ctx)
	go c.watchUpdates(ctx)
	go c.watchCerts(ctx)
	go c.watchTerms(ctx)
	go c.renewRedisKey(ctx)
	c.loadCloudflareRanges(ctx) // before the websites' files are looked at
	c.loadBlocked(ctx)
	go c.watchTraffic(ctx)
	go c.watchCloudflare(ctx)
	go c.watchCFPush(ctx)
	// Projects from 0.2 move to the aaPanel-style layout.
	c.migrateProjects(ctx)
	c.hideProjectSecrets(ctx)
	// A firewall change that was never confirmed must not outlive its timer
	// (for example across a reboot).
	if err := c.fw.DropStalePending(ctx); err != nil {
		log.Warn("could not roll back an unconfirmed firewall change", "err", err)
	}
	c.restoreBans(ctx)

	uid := uint32(0)
	if webUID > 0 {
		uid = uint32(webUID)
	}
	srv := c.RPCServer(uid)
	log.Info("core ready", "socket", paths.Socket(), "dev", dev)
	return srv.Serve(ctx, l)
}

// RPCServer returns the dispatcher with every method registered. webUID is
// the only non-root uid allowed to call it.
func (c *Core) RPCServer(webUID uint32) *rpc.Server {
	srv := rpc.NewServer(c, webUID, c.dev, c.log)
	c.register(srv)
	return srv
}

// SetClock replaces the time source. Tests use it to step through TOTP
// periods and session timeouts.
func (c *Core) SetClock(now func() time.Time) { c.now = now }

func (c *Core) register(s *rpc.Server) {
	rpc.Register(s, rpc.MWebConfig, rpc.LevelPeer, c.webConfig)
	rpc.Register(s, rpc.MGuardReport, rpc.LevelPeer, c.guardReport)

	rpc.Register(s, rpc.MAuthLogin, rpc.LevelPeer, c.login)
	rpc.Register(s, rpc.MAuthTOTP, rpc.LevelPending, c.totp)
	rpc.Register(s, rpc.MAuthEnrollStart, rpc.LevelPending, c.enrollStart)
	rpc.Register(s, rpc.MAuthEnrollConfirm, rpc.LevelPending, c.enrollConfirm)
	rpc.Register(s, rpc.MAuthMe, rpc.LevelPending, c.me)
	rpc.Register(s, rpc.MAuthLogout, rpc.LevelPending, c.logout)
	rpc.Register(s, rpc.MAuthElevate, rpc.LevelSession, c.elevate)
	rpc.Register(s, rpc.MAuthStepUp, rpc.LevelSession, c.setStepUp)
	rpc.Register(s, rpc.MAuthPassword, rpc.LevelSession, c.changePassword)
	rpc.Register(s, rpc.MAuthRecoveryRegen, rpc.LevelSession, c.recoveryRegenerate)
	rpc.Register(s, rpc.MAuthSessions, rpc.LevelSession, c.sessions)
	rpc.Register(s, rpc.MAuthSessionRevoke, rpc.LevelSession, c.sessionRevoke)

	rpc.Register(s, rpc.MSystemOverview, rpc.LevelSession, c.overview)
	rpc.Register(s, rpc.MSystemHistory, rpc.LevelSession, c.history)
	rpc.Register(s, rpc.MSystemTuning, rpc.LevelSession, c.tuning)
	rpc.Register(s, rpc.MSwap, rpc.LevelSession, c.swapStatus)
	rpc.Register(s, rpc.MSwapCreate, rpc.LevelSession, c.swapCreate)

	rpc.Register(s, rpc.MAuditList, rpc.LevelSession, c.auditList)
	rpc.Register(s, rpc.MAuditVerify, rpc.LevelSession, c.auditVerify)
	rpc.Register(s, rpc.MLoginsList, rpc.LevelSession, c.loginsList)

	rpc.Register(s, rpc.MFirewallStatus, rpc.LevelSession, c.firewallStatus)
	rpc.Register(s, rpc.MFirewallBans, rpc.LevelSession, c.firewallBans)
	rpc.Register(s, rpc.MFirewallUnban, rpc.LevelElevated, c.firewallUnban)

	rpc.Register(s, rpc.MProjectsList, rpc.LevelSession, c.projectsList)
	rpc.Register(s, rpc.MProjectsGet, rpc.LevelSession, c.projectsGet)
	rpc.Register(s, rpc.MProjectsLogs, rpc.LevelSession, c.projectsLogs)
	rpc.Register(s, rpc.MProjectsAction, rpc.LevelSession, c.projectsAction)
	rpc.Register(s, rpc.MProjectsCreate, rpc.LevelElevated, c.projectsCreate)
	rpc.Register(s, rpc.MProjectsUpdate, rpc.LevelElevated, c.projectsUpdate)
	rpc.Register(s, rpc.MProjectsCopies, rpc.LevelElevated, c.projectsCopies)
	rpc.Register(s, rpc.MProjectsDelete, rpc.LevelElevated, c.projectsDelete)
	rpc.Register(s, rpc.MProjectsFixPerms, rpc.LevelElevated, c.projectsFixPerms)

	// MariaDB and Redis. Installing, deleting, changing passwords and
	// loading data need the 2FA re-check.
	rpc.Register(s, rpc.MServicesList, rpc.LevelSession, c.servicesList)
	rpc.Register(s, rpc.MServiceInstall, rpc.LevelElevated, c.serviceInstall)
	rpc.Register(s, rpc.MServiceAction, rpc.LevelSession, c.serviceAction)
	rpc.Register(s, rpc.MServiceUpgrade, rpc.LevelElevated, c.serviceUpgrade)
	rpc.Register(s, rpc.MServiceLogs, rpc.LevelSession, c.serviceLogs)
	rpc.Register(s, rpc.MHealth, rpc.LevelSession, c.healthStatus)
	rpc.Register(s, rpc.MUpdateStatus, rpc.LevelSession, c.updateStatus)
	rpc.Register(s, rpc.MLogsSystem, rpc.LevelSession, c.logsSystem)
	rpc.Register(s, rpc.MLogsUnits, rpc.LevelSession, c.logsUnits)
	rpc.Register(s, rpc.MLogsRequests, rpc.LevelSession, c.logsRequests)
	rpc.Register(s, rpc.MRootInfo, rpc.LevelSession, c.rootInfoGet)
	rpc.Register(s, rpc.MRootPassword, rpc.LevelElevated, c.rootPassword)
	rpc.Register(s, rpc.MFirewallRules, rpc.LevelSession, c.firewallRules)
	rpc.Register(s, rpc.MFirewallApply, rpc.LevelElevated, c.firewallApply)
	rpc.Register(s, rpc.MFirewallConfirm, rpc.LevelSession, c.firewallConfirm)
	rpc.Register(s, rpc.MFirewallRollback, rpc.LevelSession, c.firewallRollback)
	rpc.Register(s, rpc.MFirewallBan, rpc.LevelElevated, c.firewallBan)
	rpc.Register(s, rpc.MFirewallBanMany, rpc.LevelElevated, c.firewallBanMany)
	rpc.Register(s, rpc.MFirewallUnbanMany, rpc.LevelElevated, c.firewallUnbanMany)
	rpc.Register(s, rpc.MAttackers, rpc.LevelSession, c.attackers)
	rpc.Register(s, rpc.MProjectsFreePort, rpc.LevelElevated, c.projectsFreePort)
	rpc.Register(s, rpc.MProjectsPyInstall, rpc.LevelSession, c.projectsPyInstall)
	rpc.Register(s, rpc.MPython, rpc.LevelSession, c.pythonInfo)
	rpc.Register(s, rpc.MPythonInstall, rpc.LevelSession, c.pythonInstall)
	rpc.Register(s, rpc.MPythonUpgrade, rpc.LevelSession, c.pythonUpgrade)
	rpc.Register(s, rpc.MPythonUninstall, rpc.LevelElevated, c.pythonUninstall)
	rpc.Register(s, rpc.MProjectsNodeInstall, rpc.LevelSession, c.projectsNodeInstall)
	rpc.Register(s, rpc.MNode, rpc.LevelSession, c.nodeInfo)
	rpc.Register(s, rpc.MTraffic, rpc.LevelSession, c.trafficSummary)
	rpc.Register(s, rpc.MTrafficSite, rpc.LevelSession, c.trafficSite)
	rpc.Register(s, rpc.MTrafficAPIs, rpc.LevelSession, c.trafficAPIs)
	rpc.Register(s, rpc.MTrafficSuspects, rpc.LevelSession, c.trafficSuspects)
	rpc.Register(s, rpc.MTrafficBanAll, rpc.LevelElevated, c.trafficBanAll)
	rpc.Register(s, rpc.MTrafficNever, rpc.LevelElevated, c.trafficNever)
	rpc.Register(s, rpc.MTrafficGuard, rpc.LevelElevated, c.trafficGuard)
	rpc.Register(s, rpc.MTrafficAttack, rpc.LevelElevated, c.trafficAttack)
	rpc.Register(s, rpc.MCloudflareGet, rpc.LevelSession, c.cloudflareGet)
	rpc.Register(s, rpc.MCloudflareBlocked, rpc.LevelSession, c.cloudflareBlocked)
	rpc.Register(s, rpc.MCloudflareConnect, rpc.LevelElevated, c.cloudflareConnect)
	rpc.Register(s, rpc.MCloudflareRemove, rpc.LevelElevated, c.cloudflareRemove)
	rpc.Register(s, rpc.MNodeInstall, rpc.LevelSession, c.nodeInstall)
	rpc.Register(s, rpc.MNodeUpgrade, rpc.LevelSession, c.nodeUpgrade)
	rpc.Register(s, rpc.MNodeUninstall, rpc.LevelElevated, c.nodeUninstall)
	rpc.Register(s, rpc.MNodeDefault, rpc.LevelSession, c.nodeDefault)
	// PHP: installing extensions and versions is like Python's; removing a
	// version and changing php.ini need the 2FA re-check.
	rpc.Register(s, rpc.MPHP, rpc.LevelSession, c.phpInfo)
	rpc.Register(s, rpc.MPHPInstall, rpc.LevelSession, c.phpInstall)
	rpc.Register(s, rpc.MPHPUpgrade, rpc.LevelSession, c.phpUpgrade)
	rpc.Register(s, rpc.MPHPUninstall, rpc.LevelElevated, c.phpUninstall)
	rpc.Register(s, rpc.MPHPExtensions, rpc.LevelSession, c.phpExtensions)
	rpc.Register(s, rpc.MPHPExtensionSet, rpc.LevelSession, c.phpExtensionSet)
	rpc.Register(s, rpc.MPHPConfig, rpc.LevelSession, c.phpConfig)
	rpc.Register(s, rpc.MPHPConfigSet, rpc.LevelElevated, c.phpConfigSet)
	rpc.Register(s, rpc.MSitesPHPAction, rpc.LevelSession, c.sitesPHPAction)
	// phpMyAdmin: removing it, like removing a PHP version, asks for 2FA.
	rpc.Register(s, rpc.MPMA, rpc.LevelSession, c.pmaStatus)
	rpc.Register(s, rpc.MPMAInstall, rpc.LevelSession, c.pmaInstall)
	rpc.Register(s, rpc.MPMASettings, rpc.LevelSession, c.pmaSettingsSet)
	rpc.Register(s, rpc.MPMAUninstall, rpc.LevelElevated, c.pmaUninstall)
	rpc.Register(s, rpc.MSitesFixPerms, rpc.LevelElevated, c.sitesFixPerms)
	rpc.Register(s, rpc.MRedisUsers, rpc.LevelSession, c.redisUsers)
	rpc.Register(s, rpc.MRedisUserSet, rpc.LevelElevated, c.redisUserSet)
	rpc.Register(s, rpc.MRedisUserDelete, rpc.LevelElevated, c.redisUserDelete)
	rpc.Register(s, rpc.MSysUpdates, rpc.LevelSession, c.sysUpdates)
	rpc.Register(s, rpc.MSysUpdatesCheck, rpc.LevelSession, c.sysUpdatesCheck)
	rpc.Register(s, rpc.MSysUpgrade, rpc.LevelElevated, c.sysUpgrade)
	rpc.Register(s, rpc.MSysUpgradeLog, rpc.LevelSession, c.sysUpgradeLog)
	rpc.Register(s, rpc.MSysReboot, rpc.LevelElevated, c.sysReboot)
	rpc.Register(s, rpc.MSysRebootCancel, rpc.LevelSession, c.sysRebootCancel)
	rpc.Register(s, rpc.MSitesList, rpc.LevelSession, c.sitesList)
	rpc.Register(s, rpc.MSitesGet, rpc.LevelSession, c.sitesGet)
	rpc.Register(s, rpc.MSitesCreate, rpc.LevelSession, c.sitesCreate)
	rpc.Register(s, rpc.MSitesUpdate, rpc.LevelSession, c.sitesUpdate)
	rpc.Register(s, rpc.MSitesDelete, rpc.LevelElevated, c.sitesDelete)
	rpc.Register(s, rpc.MSitesAPIRule, rpc.LevelElevated, c.sitesAPIRule)
	rpc.Register(s, rpc.MSitesCloudflare, rpc.LevelElevated, c.sitesCloudflare)
	rpc.Register(s, rpc.MSitesRateLimit, rpc.LevelElevated, c.sitesRateLimit)
	rpc.Register(s, rpc.MSitesSSL, rpc.LevelSession, c.sitesSSL)
	rpc.Register(s, rpc.MSitesLogs, rpc.LevelSession, c.sitesLogs)
	rpc.Register(s, rpc.MSitesCheck, rpc.LevelSession, c.sitesCheck)
	rpc.Register(s, rpc.MSitesNginx, rpc.LevelSession, c.sitesNginx)
	rpc.Register(s, rpc.MSitesNginxSet, rpc.LevelElevated, c.sitesNginxSet)
	rpc.Register(s, rpc.MSitesNginxPreview, rpc.LevelSession, c.sitesNginxPreview)
	rpc.Register(s, rpc.MSitesNginxVersion, rpc.LevelSession, c.sitesNginxVersion)
	rpc.Register(s, rpc.MSitesCustomList, rpc.LevelSession, c.sitesCustomList)
	rpc.Register(s, rpc.MSitesCustomAdd, rpc.LevelSession, c.sitesCustomAdd)
	rpc.Register(s, rpc.MSitesCustomRemove, rpc.LevelSession, c.sitesCustomRemove)
	rpc.Register(s, rpc.MSitesCustomSSL, rpc.LevelSession, c.sitesCustomSSL)
	rpc.Register(s, rpc.MAPITokensList, rpc.LevelSession, c.apiTokens)
	rpc.Register(s, rpc.MAPITokensCreate, rpc.LevelElevated, c.apiTokenCreate)
	rpc.Register(s, rpc.MAPITokensRevoke, rpc.LevelElevated, c.apiTokenRevoke)
	rpc.Register(s, rpc.MPAPIDomainAdd, rpc.LevelToken, c.papiDomainAdd)
	rpc.Register(s, rpc.MPAPIDomainGet, rpc.LevelToken, c.papiDomainGet)
	rpc.Register(s, rpc.MPAPIDomainRemove, rpc.LevelToken, c.papiDomainRemove)
	rpc.Register(s, rpc.MPAPIDocs, rpc.LevelToken, c.papiDocs)
	rpc.Register(s, rpc.MAttackerDetail, rpc.LevelSession, c.attackerDetail)
	rpc.Register(s, rpc.MGuardSettings, rpc.LevelSession, c.guardSettingsGet)
	rpc.Register(s, rpc.MGuardSettingsSet, rpc.LevelElevated, c.guardSettingsSet)
	rpc.Register(s, rpc.MUpdateApply, rpc.LevelElevated, c.updateApply)
	rpc.Register(s, rpc.MUpdateSettings, rpc.LevelElevated, c.updateSettingsSet)
	rpc.Register(s, rpc.MHealthIncidents, rpc.LevelSession, c.healthIncidents)
	rpc.Register(s, rpc.MHealthHistory, rpc.LevelSession, c.healthHistory)
	rpc.Register(s, rpc.MBoard, rpc.LevelSession, c.board)
	rpc.Register(s, rpc.MWatchItem, rpc.LevelSession, c.watchItem)
	rpc.Register(s, rpc.MWatchUsage, rpc.LevelSession, c.watchUsage)
	rpc.Register(s, rpc.MIncident, rpc.LevelSession, c.incident)
	rpc.Register(s, rpc.MIncidentLog, rpc.LevelSession, c.incidentLog)
	rpc.Register(s, rpc.MAlertPlan, rpc.LevelSession, c.planGet)
	rpc.Register(s, rpc.MAlertPlanTo, rpc.LevelElevated, c.planSet)
	rpc.Register(s, rpc.MReport, rpc.LevelSession, c.reportGet)
	rpc.Register(s, rpc.MReportSend, rpc.LevelElevated, c.reportSend)
	// The repairs are a fixed list that only puts back what the panel set
	// up (time sync, the saved firewall); nothing the caller sends runs.
	rpc.Register(s, rpc.MHealthIgnore, rpc.LevelElevated, c.healthIgnore)
	rpc.Register(s, rpc.MAlerts, rpc.LevelSession, c.alertsGet)
	rpc.Register(s, rpc.MAlertsSet, rpc.LevelElevated, c.alertsSet)
	rpc.Register(s, rpc.MAI, rpc.LevelSession, c.aiGet)
	rpc.Register(s, rpc.MAISet, rpc.LevelElevated, c.aiSet)
	rpc.Register(s, rpc.MAIModels, rpc.LevelElevated, c.aiModels)
	rpc.Register(s, rpc.MAIChats, rpc.LevelSession, c.aiChats)
	rpc.Register(s, rpc.MAIChat, rpc.LevelSession, c.aiChat)
	rpc.Register(s, rpc.MAIAsk, rpc.LevelSession, c.aiAsk)
	rpc.Register(s, rpc.MAIStop, rpc.LevelSession, c.aiStop)
	rpc.Register(s, rpc.MAIForget, rpc.LevelSession, c.aiForget)
	rpc.Register(s, rpc.MAlertsTest, rpc.LevelElevated, c.alertsTest)
	rpc.Register(s, rpc.MAlertsChats, rpc.LevelElevated, c.alertsChats)
	rpc.Register(s, rpc.MSitesPause, rpc.LevelElevated, c.sitesPause)
	rpc.Register(s, rpc.MSitesDetach, rpc.LevelSession, c.sitesDetach)
	rpc.Register(s, rpc.MSitesRedis, rpc.LevelElevated, c.sitesRedis)
	rpc.Register(s, rpc.MRedisKeys, rpc.LevelSession, c.redisKeys)
	rpc.Register(s, rpc.MRedisValue, rpc.LevelSession, c.redisValue)
	rpc.Register(s, rpc.MRedisKeysDelete, rpc.LevelElevated, c.redisKeysDelete)
	rpc.Register(s, rpc.MRedisTTL, rpc.LevelElevated, c.redisTTL)
	rpc.Register(s, rpc.MRedisOverview, rpc.LevelSession, c.redisOverview)
	rpc.Register(s, rpc.MRedisFlush, rpc.LevelElevated, c.redisFlush)
	rpc.Register(s, rpc.MHealthFix, rpc.LevelSession, c.healthFix)
	rpc.Register(s, rpc.MServiceConfig, rpc.LevelSession, c.serviceConfig)
	rpc.Register(s, rpc.MServiceConfigSet, rpc.LevelElevated, c.serviceConfigSet)
	rpc.Register(s, rpc.MServiceUninstall, rpc.LevelElevated, c.serviceUninstall)
	rpc.Register(s, rpc.MJobGet, rpc.LevelSession, c.jobGet)
	rpc.Register(s, rpc.MMariaDB, rpc.LevelSession, c.mariaStatus)
	rpc.Register(s, rpc.MMariaDBCreate, rpc.LevelSession, c.mariaCreate)
	rpc.Register(s, rpc.MMariaDBDrop, rpc.LevelElevated, c.mariaDrop)
	rpc.Register(s, rpc.MMariaDBPassword, rpc.LevelElevated, c.mariaPassword)
	rpc.Register(s, rpc.MMariaDBPasswordShow, rpc.LevelElevated, c.mariaPasswordShow)
	rpc.Register(s, rpc.MMariaDBTune, rpc.LevelElevated, c.mariaTune)
	rpc.Register(s, rpc.MMariaDBSlow, rpc.LevelSession, c.mariaSlow)
	rpc.Register(s, rpc.MMariaDBIndex, rpc.LevelElevated, c.mariaIndex)
	rpc.Register(s, rpc.MMariaDBBackup, rpc.LevelSession, c.mariaBackup)
	rpc.Register(s, rpc.MMariaDBBackups, rpc.LevelSession, c.mariaBackups)
	rpc.Register(s, rpc.MMariaDBBDelete, rpc.LevelSession, c.mariaBackupDelete)
	rpc.Register(s, rpc.MMariaDBRestore, rpc.LevelElevated, c.mariaRestore)
	rpc.RegisterStream(s, rpc.MMariaDBImport, rpc.LevelElevated, maxImport+1, c.mariaImport)
	rpc.RegisterDownload(s, rpc.MMariaDBDownload, rpc.LevelSession, c.mariaDownload)
	rpc.Register(s, rpc.MRedis, rpc.LevelSession, c.redisStatus)
	rpc.Register(s, rpc.MRedisSettings, rpc.LevelElevated, c.redisSettingsSet)

	// File manager: inside /www/wwwroot only. A signed-in session is enough;
	// what runs as which user is decided by projects, which need 2FA again.
	rpc.Register(s, rpc.MFilesList, rpc.LevelSession, c.filesList)
	rpc.Register(s, rpc.MFilesRead, rpc.LevelSession, c.filesRead)
	rpc.Register(s, rpc.MFilesSearch, rpc.LevelSession, c.filesSearch)
	rpc.Register(s, rpc.MFilesSize, rpc.LevelSession, c.filesSize)
	rpc.Register(s, rpc.MFilesOwners, rpc.LevelSession, c.filesOwners)
	rpc.Register(s, rpc.MFilesTrash, rpc.LevelSession, c.filesTrash)
	rpc.Register(s, rpc.MFilesWrite, rpc.LevelSession, c.filesWrite)
	rpc.Register(s, rpc.MFilesMkdir, rpc.LevelSession, c.filesMkdir)
	rpc.Register(s, rpc.MFilesRename, rpc.LevelSession, c.filesRename)
	rpc.Register(s, rpc.MFilesCopy, rpc.LevelSession, c.filesCopy)
	rpc.Register(s, rpc.MFilesMove, rpc.LevelSession, c.filesMove)
	rpc.Register(s, rpc.MFilesDelete, rpc.LevelSession, c.filesDelete)
	rpc.Register(s, rpc.MFilesChmod, rpc.LevelSession, c.filesChmod)
	rpc.Register(s, rpc.MFilesChown, rpc.LevelSession, c.filesChown)
	rpc.Register(s, rpc.MFilesLabel, rpc.LevelSession, c.filesLabel)
	rpc.Register(s, rpc.MFilesExtract, rpc.LevelSession, c.filesExtract)
	rpc.Register(s, rpc.MFilesCompress, rpc.LevelSession, c.filesCompress)
	rpc.Register(s, rpc.MFilesRestore, rpc.LevelSession, c.filesRestore)
	rpc.Register(s, rpc.MFilesPurge, rpc.LevelSession, c.filesPurge)
	rpc.RegisterStream(s, rpc.MFilesUpload, rpc.LevelSession, 2<<30+1, c.filesUpload)
	rpc.RegisterDownload(s, rpc.MFilesDownload, rpc.LevelSession, c.filesDownload)

	// Scheduled tasks. Creating or changing a shell task (a root command)
	// checks for the 2FA re-check itself: other kinds do not need it.
	rpc.Register(s, rpc.MTasksList, rpc.LevelSession, c.tasksList)
	rpc.Register(s, rpc.MTasksGet, rpc.LevelSession, c.tasksGet)
	rpc.Register(s, rpc.MTasksCreate, rpc.LevelSession, c.tasksCreate)
	rpc.Register(s, rpc.MTasksUpdate, rpc.LevelSession, c.tasksUpdate)
	rpc.Register(s, rpc.MTasksDelete, rpc.LevelSession, c.tasksDelete)
	rpc.Register(s, rpc.MTasksToggle, rpc.LevelSession, c.tasksToggle)
	rpc.Register(s, rpc.MTasksRun, rpc.LevelSession, c.tasksRun)
	rpc.Register(s, rpc.MTasksRunLog, rpc.LevelSession, c.tasksRunLog)
	rpc.Register(s, rpc.MTasksPreview, rpc.LevelSession, c.tasksPreview)

	// Backups and their storages. Restoring overwrites data and a storage
	// holds credentials: both need the 2FA re-check.
	rpc.Register(s, rpc.MBackupsList, rpc.LevelSession, c.backupsList)
	rpc.Register(s, rpc.MBackupsDelete, rpc.LevelSession, c.backupsDelete)
	rpc.Register(s, rpc.MBackupsRestore, rpc.LevelElevated, c.backupsRestore)
	rpc.RegisterDownload(s, rpc.MBackupsDownload, rpc.LevelSession, c.backupsDownload)
	rpc.Register(s, rpc.MBackupTargets, rpc.LevelSession, c.backupTargets)
	rpc.Register(s, rpc.MBackupTargetSet, rpc.LevelElevated, c.backupTargetSet)
	rpc.Register(s, rpc.MBackupTargetDelete, rpc.LevelElevated, c.backupTargetDelete)
	rpc.Register(s, rpc.MBackupTargetTest, rpc.LevelSession, c.backupTargetTest)

	// Browser terminal: a root shell, so opening one is a sensitive action.
	// Listing and closing them are not.
	rpc.RegisterConn(s, rpc.MTermOpen, rpc.LevelElevated, c.termOpen)
	rpc.Register(s, rpc.MTermList, rpc.LevelSession, c.termList)
	rpc.Register(s, rpc.MTermClose, rpc.LevelSession, c.termClose)
}

// janitor prunes rows that have outlived their purpose.
func (c *Core) janitor(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		c.prune(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (c *Core) prune(ctx context.Context) {
	if n, err := c.fs.PurgeOld(); err != nil && ctx.Err() == nil {
		c.log.Warn("purge recycle bin failed", "err", err)
	} else if n > 0 {
		c.log.Info("recycle bin: removed old entries", "count", n)
	}
	now := c.now().Unix()
	idle := int64(c.idleTimeout().Seconds())
	stmts := []struct {
		q    string
		args []any
	}{
		{"DELETE FROM sessions WHERE expires_at < ? OR (stage = 'full' AND last_seen < ?)", []any{now, now - idle}},
		{"DELETE FROM login_attempts WHERE ts < ?", []any{now - 90*86400}},
		{"DELETE FROM security_events WHERE ts < ?", []any{now - 30*86400}},
		// Expired bans are kept a week so repeat offenders get longer bans.
		{"DELETE FROM bans WHERE until < ?", []any{now - 7*86400}},
		{"DELETE FROM site_hours WHERE hour < ?", []any{now/3600 - traffic.LearnDays*24}},
		{"DELETE FROM traffic_suspects WHERE last < ?", []any{now - 7*86400}},
		{"DELETE FROM watch_points WHERE step = 60 AND t < ?", []any{now - watchFine}},
		{"DELETE FROM watch_points WHERE step = 900 AND t < ?", []any{now - int64(metricsKeep.Seconds())}},
		{"DELETE FROM watch_days WHERE day < ?", []any{dayOf(c.now()) - watchDaysKeep}},
		{"DELETE FROM metrics WHERE t < ?", []any{now - int64(metricsKeep.Seconds())}},
		{"DELETE FROM incidents WHERE ended > 0 AND ended < ?", []any{now - int64(incidentsKeep.Seconds())}},
		{"DELETE FROM incidents WHERE id <= (SELECT MAX(id) FROM incidents) - ?", []any{20000}},
		// Hard ceilings: these tables grow with attacker activity, so age
		// alone must not be what bounds them.
		{"DELETE FROM security_events WHERE id <= (SELECT MAX(id) FROM security_events) - ?", []any{maxEventRows}},
		{"DELETE FROM login_attempts WHERE id <= (SELECT MAX(id) FROM login_attempts) - ?", []any{maxEventRows}},
		{`DELETE FROM task_runs WHERE id IN (SELECT id FROM (SELECT id, ROW_NUMBER() OVER (PARTITION BY task_id ORDER BY id DESC) AS n
		   FROM task_runs) WHERE n > ?)`, []any{maxTaskRuns}},
	}
	for _, s := range stmts {
		if _, err := c.db.ExecContext(ctx, s.q, s.args...); err != nil && ctx.Err() == nil {
			c.log.Warn("prune failed", "err", err)
		}
	}
	// What was just deleted, and ten minutes of metrics and events, are
	// in the WAL: fold it in so the file stays small.
	if err := c.db.Checkpoint(ctx); err != nil && ctx.Err() == nil {
		c.log.Warn("wal checkpoint failed", "err", err)
	}
}

// record writes an audit entry; a failure to audit is logged, not fatal.
func (c *Core) record(ctx context.Context, call *rpc.Call, action, target, detail string, ok bool) {
	e := audit.Entry{Actor: "system", Action: action, Target: target, Detail: detail, OK: ok}
	if call != nil {
		e.IP = call.ClientIP
		if call.Session != nil || call.Token != nil {
			e.Actor = actorOf(call)
		}
	}
	if err := c.audit.Append(ctx, e); err != nil {
		c.log.Error("audit append failed", "action", action, "err", err)
	}
	// Whatever the administrator just did may have changed what the
	// health page should say.
	c.mon.invalidate()
}
