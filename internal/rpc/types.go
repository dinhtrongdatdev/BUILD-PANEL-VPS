// Package rpc is the typed contract between the unprivileged web tier and the
// root core. Every request and response struct here is also the JSON shape of
// the matching /api endpoint (the web tier forwards them unchanged).
package rpc

import (
	"vpanel/internal/sysinfo"
	"vpanel/internal/tuner"
)

// Method names. The HTTP route each one is exposed on is noted alongside.
const (
	MWebConfig   = "Web.Config"   // internal: web tier bootstrap
	MGuardReport = "Guard.Report" // internal: web tier reports probes

	MAuthLogin         = "Auth.Login"              // POST /api/auth/login
	MAuthTOTP          = "Auth.TOTP"               // POST /api/auth/totp
	MAuthEnrollStart   = "Auth.EnrollStart"        // POST /api/auth/enroll/start
	MAuthEnrollConfirm = "Auth.EnrollConfirm"      // POST /api/auth/enroll/confirm
	MAuthMe            = "Auth.Me"                 // GET  /api/auth/me
	MAuthLogout        = "Auth.Logout"             // POST /api/auth/logout
	MAuthElevate       = "Auth.Elevate"            // POST /api/auth/elevate
	MAuthStepUp        = "Auth.StepUp"             // POST /api/auth/step-up
	MAuthPassword      = "Auth.ChangePassword"     // POST /api/auth/password
	MAuthRecoveryRegen = "Auth.RecoveryRegenerate" // POST /api/auth/recovery/regenerate
	MAuthSessions      = "Auth.Sessions"           // GET  /api/auth/sessions
	MAuthSessionRevoke = "Auth.SessionRevoke"      // POST /api/auth/sessions/revoke

	MSystemOverview = "System.Overview"   // GET /api/system/overview
	MSystemHistory  = "System.History"    // GET /api/system/history
	MSystemTuning   = "System.Tuning"     // GET /api/system/tuning
	MSwap           = "System.Swap"       // GET  /api/system/swap
	MSwapCreate     = "System.SwapCreate" // POST /api/system/swap {size_mb}

	MAuditList   = "Audit.List"   // GET /api/audit?before=&limit=&q=
	MAuditVerify = "Audit.Verify" // GET /api/audit/verify
	MLoginsList  = "Logins.List"  // GET /api/logins?before=&limit=

	MFirewallStatus = "Firewall.Status" // GET  /api/firewall/status
	MFirewallUnban  = "Firewall.Unban"  // POST /api/firewall/unban
)

// Session stages.
const (
	StageTOTP   = "totp"   // password accepted, waiting for the TOTP code
	StageEnroll = "enroll" // password accepted, 2FA must be set up first
	StageFull   = "full"   // fully signed in
)

type Empty struct{}

// ---- internal (web tier <-> core only) ----

type WebConfig struct {
	Listen         string `json:"listen"`
	Entrance       string `json:"entrance"`
	TLSCertPEM     string `json:"tls_cert_pem"`
	TLSKeyPEM      string `json:"tls_key_pem"`
	GateKey        string `json:"gate_key"`
	SessionIdleSec int    `json:"session_idle_sec"`
}

type GuardReport struct {
	IP     string `json:"ip"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
	Count  int    `json:"count"`
}

// ---- auth ----

type LoginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// LoginResp.Ticket is turned into the session cookie by the web tier and is
// never sent to the browser as JSON.
type LoginResp struct {
	Ticket string `json:"ticket,omitempty"`
	Stage  string `json:"stage"`
}

// CodeReq carries a 6-digit TOTP code. Auth.TOTP also accepts a recovery code.
type CodeReq struct {
	Code string `json:"code"`
}

// StageResp.Ticket is the rotated session token issued when a session is
// promoted to full; like LoginResp.Ticket it only ever travels as a cookie.
type StageResp struct {
	Ticket string `json:"ticket,omitempty"`
	Stage  string `json:"stage"`
}

type EnrollStartResp struct {
	Secret     string `json:"secret"`
	OTPAuthURL string `json:"otpauth_url"`
	Issuer     string `json:"issuer"`
	Account    string `json:"account"`
}

type EnrollConfirmResp struct {
	Ticket        string   `json:"ticket,omitempty"`
	Stage         string   `json:"stage"`
	RecoveryCodes []string `json:"recovery_codes"`
}

type MeResp struct {
	Username      string `json:"username"`
	Stage         string `json:"stage"`
	ElevatedUntil int64  `json:"elevated_until"`
	TOTPEnabled   bool   `json:"totp_enabled"`
	RecoveryLeft  int    `json:"recovery_left"`
	Hostname      string `json:"hostname"`
	Version       string `json:"version"`
	// StepUp: sensitive actions ask for the 2FA code again after sign-in.
	StepUp bool `json:"step_up"`
}

type ElevateResp struct {
	ElevatedUntil int64 `json:"elevated_until"`
}

// StepUpReq turns the 2FA re-check of sensitive actions on or off. Either
// way the current 2FA code is required.
type StepUpReq struct {
	Enabled bool   `json:"enabled"`
	Code    string `json:"code"`
}

type StepUpResp struct {
	StepUp bool `json:"step_up"`
}

type ChangePasswordReq struct {
	Old  string `json:"old"`
	New  string `json:"new"`
	Code string `json:"code"`
}

type RecoveryCodesResp struct {
	RecoveryCodes []string `json:"recovery_codes"`
}

type SessionInfo struct {
	ID        string `json:"id"`
	IP        string `json:"ip"`
	UserAgent string `json:"user_agent"`
	CreatedAt int64  `json:"created_at"`
	LastSeen  int64  `json:"last_seen"`
	Current   bool   `json:"current"`
}

type SessionsResp struct {
	Sessions []SessionInfo `json:"sessions"`
}

type SessionRevokeReq struct {
	ID string `json:"id"`
}

// ---- system ----

type TuningResp struct {
	Hardware tuner.Hardware `json:"hardware"`
	Plan     tuner.Plan     `json:"plan"`
}

type (
	OverviewResp = sysinfo.Overview
	HistoryResp  = sysinfo.History
)

// ---- audit & login history ----

// ListReq pages backwards: pass the smallest id seen as Before to get older rows.
type ListReq struct {
	Before int64  `json:"before"`
	Limit  int    `json:"limit"`
	Query  string `json:"q"`
}

type AuditEntry struct {
	ID     int64  `json:"id"`
	Time   int64  `json:"time"`
	Actor  string `json:"actor"`
	IP     string `json:"ip"`
	Action string `json:"action"`
	Target string `json:"target"`
	Detail string `json:"detail"`
	OK     bool   `json:"ok"`
}

type AuditListResp struct {
	Items      []AuditEntry `json:"items"`
	NextBefore int64        `json:"next_before"`
}

// AuditVerifyResp reports whether the hash chain is intact. BrokenAt is the id
// of the first row that does not match, or 0.
type AuditVerifyResp struct {
	OK       bool  `json:"ok"`
	Count    int64 `json:"count"`
	BrokenAt int64 `json:"broken_at"`
}

type LoginAttempt struct {
	ID        int64  `json:"id"`
	Time      int64  `json:"time"`
	IP        string `json:"ip"`
	Username  string `json:"username"`
	OK        bool   `json:"ok"`
	Reason    string `json:"reason"`
	UserAgent string `json:"user_agent"`
}

type LoginsListResp struct {
	Items      []LoginAttempt `json:"items"`
	NextBefore int64          `json:"next_before"`
}

// ---- firewall ----

type Ban struct {
	IP     string `json:"ip"`
	Reason string `json:"reason"`
	Until  int64  `json:"until"`
	Count  int    `json:"count"`
	// Cloudflare refuses it as well (set by Firewall.Bans).
	AtCloudflare bool `json:"at_cloudflare,omitempty"`
}

type FirewallStatus struct {
	Active    bool  `json:"active"`
	PanelPort int   `json:"panel_port"`
	SSHPorts  []int `json:"ssh_ports"`
	WebPorts  []int `json:"web_ports"`
	Bans      []Ban `json:"bans"`
}

type UnbanReq struct {
	IP string `json:"ip"`
}

// TakeTicket removes and returns the session token so it can be set as a
// cookie and never serialised to the browser.
func (r *LoginResp) TakeTicket() string         { t := r.Ticket; r.Ticket = ""; return t }
func (r *StageResp) TakeTicket() string         { t := r.Ticket; r.Ticket = ""; return t }
func (r *EnrollConfirmResp) TakeTicket() string { t := r.Ticket; r.Ticket = ""; return t }

// ---- Go projects ----

// Method names for Go projects, with the HTTP route each is exposed on.
// {name} is the project name.
const (
	MProjectsList     = "Projects.List"           // GET  /api/projects
	MProjectsGet      = "Projects.Get"            // GET  /api/projects/{name}
	MProjectsCreate   = "Projects.Create"         // POST /api/projects
	MProjectsUpdate   = "Projects.Update"         // POST /api/projects/{name}
	MProjectsDelete   = "Projects.Delete"         // POST /api/projects/{name}/delete
	MProjectsAction   = "Projects.Action"         // POST /api/projects/{name}/action
	MProjectsFixPerms = "Projects.FixPermissions" // POST /api/projects/{name}/fix-permissions
	MProjectsFreePort = "Projects.FreePort"       // POST /api/projects/{name}/free-port
	MProjectsLogs     = "Projects.Logs"           // GET  /api/projects/{name}/logs?lines=&after=
	// MProjectsPyInstall prepares a Python project's environment and
	// installs its packages (a job).
	MProjectsPyInstall = "Projects.PythonInstall" // POST /api/projects/{name}/python-install
	// MProjectsNodeInstall installs a Node.js project's packages (a job).
	MProjectsNodeInstall = "Projects.NodeInstall" // POST /api/projects/{name}/node-install
)

// ProjectListReq. Runtime "" lists Go projects, "python" Python projects,
// "node" Node.js projects.
type ProjectListReq struct {
	Runtime string `json:"runtime"`
}

// EnvVar is one environment variable of a project.
type EnvVar struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ProjectSettings is what an administrator chooses for a project, aaPanel
// style: the files are put in place with the file manager, and the project
// points at them.
//
// Exec is the absolute path of the program to run, inside /www/wwwroot
// (for example /www/wwwroot/myapp/server). Dir is the working directory and
// the directory the program owns and may write to; empty means the
// directory Exec is in. Both must be under /www/wwwroot, and one project's
// directory may not contain another's.
//
// Sandbox is "strict" (default), "standard" or "compat". MemoryMaxMB and
// CPUQuotaPct of 0 mean "no limit". AllowJIT lifts the write-xor-execute
// memory rule for programs that embed a JIT.
type ProjectSettings struct {
	Name        string   `json:"name"`
	Exec        string   `json:"exec"`
	Dir         string   `json:"dir"`
	Port        int      `json:"port"`
	Args        []string `json:"args"`
	Env         []EnvVar `json:"env"`
	Sandbox     string   `json:"sandbox"`
	MemoryMaxMB int      `json:"memory_max_mb"`
	CPUQuotaPct int      `json:"cpu_quota_pct"`
	AllowJIT    bool     `json:"allow_jit"`

	// Runtime: "" (a Go program, Exec) or "python". A Python project runs
	// from Dir with its own environment (Dir/.venv) on Python (the minor
	// version, "3.13"). Start: "gunicorn" (WSGI: Flask, Django) or
	// "uvicorn" (ASGI: FastAPI), serving App ("module:object", or
	// "module:factory()"), or "command": the environment's python runs Args
	// (e.g. main.py). Workers 0 = from the CPU and memory. Writable lists
	// the folders inside Dir the running app may write to (default data);
	// the rest of Dir, its code and environment, is read-only while it
	// runs. NoBuild installs ready-made wheels only. Exec is not used.
	Runtime  string   `json:"runtime"`
	Python   string   `json:"python"`
	Start    string   `json:"start"`
	App      string   `json:"app"`
	Workers  int      `json:"workers"`
	Writable []string `json:"writable"`
	NoBuild  bool     `json:"no_build"`

	// Runtime "node": a Node.js project runs from Dir on Node (the major
	// version, "24"). Start: "script" runs the script App of package.json
	// ("start"), "command" runs Args with node ("server.js"). Writable is as
	// for Python; NoBuild installs packages without running their install
	// scripts.
	//
	// Start "shell" runs Command, whatever the administrator typed
	// ("npm start", "./target/release/app"), with bash; Node may then be ""
	// (a program that needs no Node.js). BuildCmd is what builds the project:
	// the panel only shows it, the administrator runs it in the Terminal.
	Node     string `json:"node"`
	Command  string `json:"command"`
	BuildCmd string `json:"build_cmd"`

	// CopyPorts: more copies of the app run beside the first, each on its
	// own port, and the project's websites share their visitors among all.
	// Sticky keeps a visitor on one copy (an app that remembers who is
	// signed in in its own memory). Set by Projects.Copies only:
	// Projects.Update keeps what is stored.
	CopyPorts []int `json:"copy_ports,omitempty"`
	Sticky    bool  `json:"sticky,omitempty"`
}

// SetName lets the web tier fill the name from the URL path.
func (p *ProjectSettings) SetName(n string) { p.Name = n }

// ProjectStatus is the live state of a project's service.
// State: running, starting, stopped, failed, or no_binary (the file Exec
// names does not exist, or is not a Linux program for this machine).
type ProjectStatus struct {
	State     string  `json:"state"`
	PID       int     `json:"pid"`
	Since     int64   `json:"since"`
	Restarts  int     `json:"restarts"`
	MemoryMB  float64 `json:"memory_mb"`
	CPUSec    float64 `json:"cpu_sec"`
	LastExit  string  `json:"last_exit"`
	Listening bool    `json:"listening"`
	// ListenPorts: the ports the project's processes listen on (project
	// page only). An app that ignores PORT shows another port here.
	// PortBusy describes another process holding the project's port.
	ListenPorts []int  `json:"listen_ports"`
	PortBusy    string `json:"port_busy"`
	// ExecProblem explains why State is no_binary.
	ExecProblem string `json:"exec_problem"`
	// Copies: every copy when there are several (the first one too). State,
	// PID and Since above are the first one's; the numbers are of all.
	Copies []ProjectCopy `json:"copies,omitempty"`
}

// ProjectCopy is one of the copies of a project.
type ProjectCopy struct {
	Port      int     `json:"port"`
	State     string  `json:"state"`
	Listening bool    `json:"listening"`
	MemoryMB  float64 `json:"memory_mb"`
}

const MProjectsCopies = "Projects.Copies" // POST /api/projects/{name}/copies (2FA re-check)

// ProjectCopiesReq sets how many copies of a project run (1 = only itself).
type ProjectCopiesReq struct {
	Name   string `json:"name"`
	Copies int    `json:"copies"`
	Sticky bool   `json:"sticky"`
}

// SetName lets the web tier fill the name from the URL path.
func (p *ProjectCopiesReq) SetName(n string) { p.Name = n }

// Project is a Go application run by the panel as its own system user.
// Env is only filled by Projects.Get.
type Project struct {
	ProjectSettings
	User      string        `json:"user"`
	CreatedAt int64         `json:"created_at"`
	Status    ProjectStatus `json:"status"`
	// Python projects: VenvPython is the version in the project's
	// environment ("" before the first install); Job is the latest package
	// install.
	VenvPython string `json:"venv_python,omitempty"`
	Job        *Job   `json:"job,omitempty"`
	// Code: what the project's folder holds (Python projects).
	Code *PythonCode `json:"code,omitempty"`
	// Node.js projects: NodeVersion is the installed release of the chosen
	// version ("" = not installed), NodeCode what the folder holds. Job is
	// used too.
	NodeVersion string    `json:"node_version,omitempty"`
	NodeCode    *NodeCode `json:"node_code,omitempty"`
}

// NodeCode tells the steps of a Node.js project's page what is done: Files
// counts the folder's entries besides node_modules (up to 1000); Manifest:
// package.json is there, with these Scripts and Deps packages; Lock is the
// lock file packages are installed from ("" = none); Modules: the packages
// are there; Engines the Node.js versions the project asks for; Entry the
// file the app starts from ("" when it runs a script or cannot be told).
type NodeCode struct {
	Files      int      `json:"files"`
	Manifest   bool     `json:"manifest"`
	Scripts    []string `json:"scripts"`
	Deps       int      `json:"deps"`
	Lock       string   `json:"lock"`
	Modules    bool     `json:"modules"`
	Engines    string   `json:"engines"`
	Entry      string   `json:"entry"`
	EntryFound bool     `json:"entry_found"`
}

// PythonCode tells the steps of a Python project's page what is done:
// Files counts the folder's entries besides .venv (up to 1000); Deps is the
// file packages are installed from ("uv.lock", "requirements.txt",
// "pyproject.toml" or ""); Entry the file the app starts from ("" when it
// cannot be told) and EntryFound whether it is there.
type PythonCode struct {
	Files      int    `json:"files"`
	Deps       string `json:"deps"`
	Entry      string `json:"entry"`
	EntryFound bool   `json:"entry_found"`
}

// ProjectDefaults are the values suggested for a new project on this VPS.
// Root is the only directory projects may live in.
type ProjectDefaults struct {
	MemoryMaxMB int    `json:"memory_max_mb"`
	CPUCores    int    `json:"cpu_cores"`
	NextPort    int    `json:"next_port"`
	Root        string `json:"root"`
	// Pythons: the Python versions installed (minor, newest first).
	Pythons []string `json:"pythons"`
	// Nodes: the Node.js versions installed (major, newest first).
	Nodes []string `json:"nodes"`
}

type ProjectListResp struct {
	Projects []Project       `json:"projects"`
	Defaults ProjectDefaults `json:"defaults"`
}

// ---- Python ----

const (
	MPython          = "Python.Info"      // GET  /api/python
	MPythonInstall   = "Python.Install"   // POST /api/python/install
	MPythonUpgrade   = "Python.Upgrade"   // POST /api/python/upgrade
	MPythonUninstall = "Python.Uninstall" // POST /api/python/uninstall (2FA re-check)
)

// PythonInfo. UV is the installed uv ("" = none yet; Python installs it
// first); UVWanted the version this panel installs. Installed: newest
// first. Available: the newest release of each version uv can install
// here (empty until uv is there). Job: the latest install, upgrade or
// removal.
type PythonInfo struct {
	UV        string          `json:"uv"`
	UVWanted  string          `json:"uv_wanted"`
	Dir       string          `json:"dir"`
	Installed []PythonVersion `json:"installed"`
	Available []string        `json:"available"`
	Job       *Job            `json:"job"`
}

// PythonVersion is an installed Python: Version "3.13.1", Minor "3.13";
// Upgrade is a newer release of it uv can install ("" = up to date);
// Projects use it.
type PythonVersion struct {
	Version  string   `json:"version"`
	Minor    string   `json:"minor"`
	Upgrade  string   `json:"upgrade"`
	Projects []string `json:"projects"`
}

// ---- Traffic ----

const (
	MTraffic     = "Traffic.Summary" // GET /api/traffic?window=
	MTrafficSite = "Traffic.Site"    // GET /api/traffic/site?name=&window=
)

// TrafficReq. Window: minutes, 1, 5 (default), 15 or 60. Name: a website
// (Traffic.Site).
type TrafficReq struct {
	Window int    `json:"window"`
	Name   string `json:"name"`
}

// TrafficSite is what one website received over the window, from its
// access log. AvgMs: average response time (-1 = not in its log); IPs:
// distinct addresses (at least); TopIP the address that sent the most and
// whether it came through Cloudflare; Proxied: requests through Cloudflare.
// Series and Err5: requests and 5xx answers per minute, oldest first, the
// last the current minute. ProjectMemMB and ProjectCPU (% of one core, -1 =
// unknown) are the project the website sends its traffic to.
type TrafficSite struct {
	Name         string  `json:"name"`
	Domain       string  `json:"domain"`
	Kind         string  `json:"kind"`
	Project      string  `json:"project"`
	Req          int     `json:"req"`
	S2           int     `json:"s2"`
	S3           int     `json:"s3"`
	S4           int     `json:"s4"`
	S5           int     `json:"s5"`
	Bytes        int64   `json:"bytes"`
	AvgMs        int     `json:"avg_ms"`
	IPs          int     `json:"ips"`
	TopIP        string  `json:"top_ip"`
	TopIPReq     int     `json:"top_ip_req"`
	TopProxied   bool    `json:"top_proxied"`
	Proxied      int     `json:"proxied"`
	Series       []int   `json:"series"`
	Err5         []int   `json:"err5"`
	ProjectMemMB float64 `json:"project_mem_mb"`
	ProjectCPU   float64 `json:"project_cpu"`
	// S429: requests refused by the rate limit (or answered 429 by the app);
	// Rate: the website's limit, requests per second (0 = none).
	S429 int `json:"s429"`
	Rate int `json:"rate"`
	// Requests per minute. Usual: what the website receives in an ordinary
	// minute at this hour of the day, and UsualIP its busiest visitor, both
	// learned (-1 = not yet); Limit and LimitIP: what is out of the ordinary
	// (0 = not known yet). Learned: hours learned from; Now: the last minute.
	// Blocked: requests of Req refused because the address is banned.
	Now     int `json:"now"`
	Usual   int `json:"usual"`
	UsualIP int `json:"usual_ip"`
	Limit   int `json:"limit"`
	LimitIP int `json:"limit_ip"`
	Learned int `json:"learned"`
	Blocked int `json:"blocked"`
	// What it does by itself when attacked: ban the addresses, have
	// Cloudflare check every visitor (Under Attack). Cloudflare: a token
	// manages its domain. AttackUntil: that mode is on until then (0 = off),
	// AttackError why it could not be switched.
	Auto        bool   `json:"auto"`
	Attack      bool   `json:"attack"`
	Cloudflare  bool   `json:"cloudflare"`
	AttackUntil int64  `json:"attack_until"`
	AttackError string `json:"attack_error"`
}

const (
	MTrafficSuspects = "Traffic.Suspects" // GET  /api/traffic/suspects
	MTrafficBanAll   = "Traffic.BanAll"   // POST /api/traffic/suspects/ban (2FA re-check)
	MTrafficNever    = "Traffic.Never"    // POST /api/traffic/never (2FA re-check)

	MTrafficGuard  = "Traffic.Guard"  // POST /api/traffic/guard (2FA re-check)
	MTrafficAttack = "Traffic.Attack" // POST /api/traffic/attack (2FA re-check)

	// Cloudflare accounts that take the bans over.
	MCloudflareGet     = "Cloudflare.Get"     // GET  /api/cloudflare
	MCloudflareBlocked = "Cloudflare.Blocked" // GET  /api/cloudflare/blocked?q=&limit=&offset=
	MCloudflareConnect = "Cloudflare.Connect" // POST /api/cloudflare/connect (2FA re-check)
	MCloudflareRemove  = "Cloudflare.Remove"  // POST /api/cloudflare/remove (2FA re-check)
)

// TrafficSuspect is an address that sent far more than the website's visitors
// usually do: Peak requests in one minute, where IPLimit is out of the
// ordinary. Level 2: there are other signs of an attack too. Proxied: it came
// through Cloudflare.
type TrafficSuspect struct {
	Site    string `json:"site"`
	Domain  string `json:"domain"`
	IP      string `json:"ip"`
	Proxied bool   `json:"proxied"`
	First   int64  `json:"first"`
	Last    int64  `json:"last"`
	Peak    int    `json:"peak"`
	IPLimit int    `json:"ip_limit"`
	Level   int    `json:"level"`
	Reason  string `json:"reason"`
	Banned  bool   `json:"banned"`
	// Cloudflare refuses it, before it reaches the VPS.
	AtCloudflare bool `json:"at_cloudflare"`
	// Until: when its ban ends. Sites: domains it went to, the worst first
	// (five); MoreSites: how many websites besides the first.
	Until     int64    `json:"until"`
	Sites     []string `json:"sites"`
	MoreSites int      `json:"more_sites"`
}

// SuspectsFilter. State: now (clear signs, in the last ten minutes, not
// banned), open (not banned), banned, "" = all. Via: cf, direct, "" = both.
type SuspectsFilter struct {
	State string `json:"state"`
	Site  string `json:"site"`
	Via   string `json:"via"`
	Query string `json:"q"`
}

type TrafficSuspectsReq struct {
	SuspectsFilter
	Limit  int `json:"limit"` // 20
	Offset int `json:"offset"`
}

// SuspectCounts are addresses by state, under the rest of the filter.
type SuspectCounts struct {
	Now    int `json:"now"`
	Open   int `json:"open"`
	Banned int `json:"banned"`
	All    int `json:"all"`
}

type SuspectSite struct {
	Name   string `json:"name"`
	Domain string `json:"domain"`
	N      int    `json:"n"`
}

// TrafficBanAllReq bans every address that fits the filter (3,000 at most).
type TrafficBanAllReq struct {
	SuspectsFilter
	Hours  int    `json:"hours"`
	Reason string `json:"reason"`
}

// TrafficBanAllResp. Refused: why some were not banned (20 of Failed).
type TrafficBanAllResp struct {
	Done    int         `json:"done"`
	Failed  int         `json:"failed"`
	Refused []BanResult `json:"refused"`
}

// NeverBan is an address or network that is never banned for what it sends.
type NeverBan struct {
	IP   string `json:"ip"`
	Note string `json:"note"`
}

// TrafficSuspectsResp: a page of the last week's, the most urgent first, of
// Total. Sites: the websites that have any. Blocked: how
// many banned addresses nginx refuses as they come through Cloudflare;
// BlockError: why nginx did not take the list ("" = it did).
type TrafficSuspectsResp struct {
	Items      []TrafficSuspect `json:"items"`
	Total      int              `json:"total"`
	Counts     SuspectCounts    `json:"counts"`
	Sites      []SuspectSite    `json:"sites"`
	Never      []NeverBan       `json:"never"`
	Blocked    int              `json:"blocked"`
	BlockError string           `json:"block_error"`
}

// TrafficNeverReq replaces the list. Bans of addresses on it are lifted.
type TrafficNeverReq struct {
	Items []NeverBan `json:"items"`
}

// TrafficGuardReq says what websites do by themselves when attacked: ban the
// addresses, have Cloudflare check every visitor.
type TrafficGuardReq struct {
	Names  []string `json:"names"`
	Auto   bool     `json:"auto"`
	Attack bool     `json:"attack"`
}

// TrafficAttackReq switches Cloudflare's Under Attack mode on for an hour,
// or off.
type TrafficAttackReq struct {
	Name string `json:"name"`
	On   bool   `json:"on"`
}

// CloudflareZone is a domain a connection manages. Sites: websites here that
// use it. Active: Cloudflare serves it now.
type CloudflareZone struct {
	Name   string `json:"name"`
	Active bool   `json:"active"`
	Sites  int    `json:"sites"`
}

// CloudflareConn is a connected account. Rules: addresses it blocks for this
// panel. Levels: the token may switch Under Attack mode. Error: why the last call failed ("" = it did not). Removing: its
// rules are being taken back.
type CloudflareConn struct {
	ID       string           `json:"id"`
	Account  string           `json:"account"`
	Added    int64            `json:"added"`
	Zones    []CloudflareZone `json:"zones"`
	Rules    int              `json:"rules"`
	Levels   bool             `json:"levels"`
	Error    string           `json:"error"`
	Removing bool             `json:"removing"`
}

// CloudflareResp. Blocked: addresses refused at Cloudflare. Missing: domains
// whose visitors come through Cloudflare and that no connection manages.
type CloudflareResp struct {
	Conns   []CloudflareConn `json:"conns"`
	Blocked int              `json:"blocked"`
	Missing []string         `json:"missing"`
}

// CloudflareBlocked is an address (an IPv6 network) refused at Cloudflare for
// this panel. Domains: where; Since: since when; Until: when the ban ends, 0
// when it is over and Cloudflare is about to be told.
type CloudflareBlocked struct {
	IP      string   `json:"ip"`
	Reason  string   `json:"reason"`
	Domains []string `json:"domains"`
	Since   int64    `json:"since"`
	Until   int64    `json:"until"`
}

// CloudflareBlockedResp. Total: those matching the search; All: every one.
type CloudflareBlockedResp struct {
	Total int                 `json:"total"`
	All   int                 `json:"all"`
	Items []CloudflareBlocked `json:"items"`
}

type CloudflareConnectReq struct {
	Token string `json:"token"`
}

type CloudflareRemoveReq struct {
	ID string `json:"id"`
}

// TrafficResp. Since: when counting started (the panel's start; it reads
// the end of each log again then). Logging: nginx is installed. Skipped:
// bytes of log not read because they came faster than they could be.
type TrafficResp struct {
	Window  int           `json:"window"`
	Since   int64         `json:"since"`
	Logging bool          `json:"logging"`
	Skipped int64         `json:"skipped"`
	Sites   []TrafficSite `json:"sites"`
}

// TrafficCount is an address, path or browser and how many requests it
// sent; Banned: an address banned now.
type TrafficCount struct {
	Value   string `json:"value"`
	N       int    `json:"n"`
	Proxied bool   `json:"proxied"`
	Banned  bool   `json:"banned"`
}

// TrafficDetail is one website over the window, with the addresses (50),
// paths (30) and browsers (20) that sent the most; the *Other fields count
// the requests from the rest.
type TrafficDetail struct {
	TrafficSite
	Window     int            `json:"window"`
	IPList     []TrafficCount `json:"ip_list"`
	Paths      []TrafficCount `json:"paths"`
	UAs        []TrafficCount `json:"uas"`
	IPsOther   int            `json:"ips_other"`
	PathsOther int            `json:"paths_other"`
	UAsOther   int            `json:"uas_other"`
}

// ---- Node.js ----

const (
	MNode          = "Node.Info"      // GET  /api/node
	MNodeInstall   = "Node.Install"   // POST /api/node/install
	MNodeUpgrade   = "Node.Upgrade"   // POST /api/node/upgrade
	MNodeUninstall = "Node.Uninstall" // POST /api/node/uninstall (2FA re-check)
	MNodeDefault   = "Node.Default"   // POST /api/node/default
)

// NodeInfo. Installed: newest first. Available: the newest release of each
// LTS version (just major versions while nodejs.org cannot be reached).
// Job: the latest install, upgrade or removal.
//
// Default: the version the server's shell (Terminal, SSH) runs as node, npm
// and npx ("" = none); Foreign: /usr/local/bin has a node of its own, which
// the panel leaves alone.
type NodeInfo struct {
	Dir       string        `json:"dir"`
	Default   string        `json:"default"`
	Foreign   bool          `json:"foreign"`
	Installed []NodeVersion `json:"installed"`
	Available []string      `json:"available"`
	Job       *Job          `json:"job"`
}

// NodeVersion is an installed Node.js: Version "24.24.0", Major "24";
// Upgrade is a newer release of it ("" = up to date); Projects use it.
type NodeVersion struct {
	Version  string   `json:"version"`
	Major    string   `json:"major"`
	Upgrade  string   `json:"upgrade"`
	Projects []string `json:"projects"`
}

// NodeVersionReq.Version is a major version ("24").
type NodeVersionReq struct {
	Version string `json:"version"`
}

// ---- PHP ----

const (
	MPHP             = "PHP.Info"         // GET  /api/php
	MPHPInstall      = "PHP.Install"      // POST /api/php/install
	MPHPUpgrade      = "PHP.Upgrade"      // POST /api/php/upgrade
	MPHPUninstall    = "PHP.Uninstall"    // POST /api/php/uninstall (2FA re-check)
	MPHPExtensions   = "PHP.Extensions"   // GET  /api/php/extensions?version=
	MPHPExtensionSet = "PHP.ExtensionSet" // POST /api/php/extensions
	MPHPConfig       = "PHP.Config"       // GET  /api/php/config?version=
	MPHPConfigSet    = "PHP.ConfigSet"    // POST /api/php/config (2FA re-check)
)

// PHPInfo. Source says where packages come from; Repo whether the
// packages.sury.org repository is configured yet. Installed: newest first.
// Available: versions that can be installed (before the repository is
// added, the usual list). Brotli: nginx compresses with brotli too.
type PHPInfo struct {
	Source    string       `json:"source"`
	Repo      bool         `json:"repo"`
	Installed []PHPVersion `json:"installed"`
	Available []string     `json:"available"`
	Job       *Job         `json:"job"`
	Brotli    bool         `json:"brotli"`
}

// PHPVersion is an installed PHP: Minor "8.3", Version "8.3.14"; Upgrade
// a newer release apt can install; EOL: no more security fixes from PHP;
// Sites use it.
type PHPVersion struct {
	Minor   string   `json:"minor"`
	Version string   `json:"version"`
	Upgrade string   `json:"upgrade"`
	EOL     bool     `json:"eol"`
	Sites   []string `json:"sites"`
}

// PHPVersionReq.Version is a minor version ("8.3").
type PHPVersionReq struct {
	Version string `json:"version"`
}

// PHPExtension is one extension of a version. Builtin ones are always on.
type PHPExtension struct {
	Module    string `json:"module"`
	Label     string `json:"label"`
	Package   string `json:"package"`
	Installed bool   `json:"installed"`
	Enabled   bool   `json:"enabled"`
	Builtin   bool   `json:"builtin"`
}

type PHPExtensionsResp struct {
	Version    string         `json:"version"`
	Extensions []PHPExtension `json:"extensions"`
}

// PHPExtensionSetReq switches an extension on (installing its package if
// needed) or off; the websites on the version restart.
type PHPExtensionSetReq struct {
	Version string `json:"version"`
	Module  string `json:"module"`
	Enabled bool   `json:"enabled"`
}

// PHPConfigSetReq: like ServiceConfigSetReq, for one version.
type PHPConfigSetReq struct {
	Version string            `json:"version"`
	Values  map[string]string `json:"values"`
	Custom  string            `json:"custom"`
}

// PythonVersionReq.Version is a minor version ("3.13").
type PythonVersionReq struct {
	Version string `json:"version"`
}

type ProjectNameReq struct {
	Name string `json:"name"`
}

func (p *ProjectNameReq) SetName(n string) { p.Name = n }

// ProjectActionReq.Action is start, stop or restart.
type ProjectActionReq struct {
	Name   string `json:"name"`
	Action string `json:"action"`
}

func (p *ProjectActionReq) SetName(n string) { p.Name = n }

// ProjectLogsReq pages forward: pass the cursor of the previous reply as
// After to get only newer lines.
type ProjectLogsReq struct {
	Name  string `json:"name"`
	Lines int    `json:"lines"`
	After string `json:"after"`
}

// LogEntry is one journal line. System marks lines written by systemd about
// the service (started, exited with code, restart scheduled) rather than by
// the application. Time is unix milliseconds. Priority follows syslog
// (3 = error, 4 = warning, 6 = info).
type LogEntry struct {
	Time     int64  `json:"time"`
	Priority int    `json:"priority"`
	PID      int    `json:"pid"`
	System   bool   `json:"system"`
	Message  string `json:"message"`
}

type ProjectLogsResp struct {
	Entries []LogEntry `json:"entries"`
	Cursor  string     `json:"cursor"`
}

// ---- file manager ----

// The file manager works inside /www/wwwroot only. Every path in these
// requests and replies is absolute ("/www/wwwroot/myapp/web/index.html").
// New files and directories take the owner of the directory they are made
// in, so files put into a project's directory belong to that project.
const (
	MFilesList     = "Files.List"     // GET  /api/files?path=
	MFilesRead     = "Files.Read"     // GET  /api/files/read?path=
	MFilesWrite    = "Files.Write"    // POST /api/files/write
	MFilesMkdir    = "Files.Mkdir"    // POST /api/files/mkdir
	MFilesRename   = "Files.Rename"   // POST /api/files/rename
	MFilesCopy     = "Files.Copy"     // POST /api/files/copy
	MFilesMove     = "Files.Move"     // POST /api/files/move
	MFilesDelete   = "Files.Delete"   // POST /api/files/delete
	MFilesChmod    = "Files.Chmod"    // POST /api/files/chmod
	MFilesChown    = "Files.Chown"    // POST /api/files/chown
	MFilesExtract  = "Files.Extract"  // POST /api/files/extract
	MFilesCompress = "Files.Compress" // POST /api/files/compress
	MFilesSearch   = "Files.Search"   // GET  /api/files/search?path=&q=
	MFilesSize     = "Files.Size"     // GET  /api/files/size?path=
	MFilesOwners   = "Files.Owners"   // GET  /api/files/owners
	MFilesUpload   = "Files.Upload"   // PUT  /api/files/upload?dir=&name=&overwrite=1  (raw file body)
	MFilesDownload = "Files.Download" // GET  /api/files/download?path=  (a directory downloads as .zip)
	MFilesTrash    = "Files.Trash"    // GET  /api/files/trash
	MFilesRestore  = "Files.Restore"  // POST /api/files/trash/restore
	MFilesPurge    = "Files.Purge"    // POST /api/files/trash/purge   ({"id":""} empties the bin)
	MFilesLabel    = "Files.Label"    // POST /api/files/label
)

// FileEntry describes one file or directory. Type is "file", "dir" or
// "link". Mode is the octal permission ("0755"), Perm the ls-style string
// ("rwxr-xr-x"). Executable is set for a regular file with an execute bit.
// MTime is unix seconds.
type FileEntry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Type       string `json:"type"`
	Size       int64  `json:"size"`
	Mode       string `json:"mode"`
	Perm       string `json:"perm"`
	Owner      string `json:"owner"`
	Group      string `json:"group"`
	MTime      int64  `json:"mtime"`
	LinkTarget string `json:"link_target,omitempty"`
	Executable bool   `json:"executable"`
	// Tags and Note: what the administrator wrote on the path (Files.Label).
	// Uses: for a directory, the projects and websites whose folder it is or
	// holds; the panel finds them itself. Filled in by Files.List only.
	Tags []string  `json:"tags,omitempty"`
	Note string    `json:"note,omitempty"`
	Uses []FileUse `json:"uses,omitempty"`
}

// FileUse is a project or website living in (or below) a directory. Kind is
// "go", "python" or "website"; Path is that project's own folder.
type FileUse struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// FileLabelReq sets the tags (at most 8, 24 characters each) and the note
// (at most 500 characters) of a path; both empty clears them.
type FileLabelReq struct {
	Path string   `json:"path"`
	Tags []string `json:"tags"`
	Note string   `json:"note"`
}

// FilePathReq names one path. It is also the query of the GET routes.
type FilePathReq struct {
	Path string `json:"path"`
}

// FileListResp lists a directory, directories first then by name. Parent is
// "" at the top (/www/wwwroot). Truncated is set when the directory holds
// more entries than one reply carries (5000).
type FileListResp struct {
	Path      string      `json:"path"`
	Parent    string      `json:"parent"`
	Entries   []FileEntry `json:"entries"`
	Truncated bool        `json:"truncated"`
}

// FileReadResp is a text file for the editor (at most 2 MB, valid UTF-8).
type FileReadResp struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Size    int64  `json:"size"`
	MTimeMs int64  `json:"mtime_ms"`
}

// FileWriteReq saves a text file. With Create the file must not exist yet.
// ExpectMTimeMs, when non-zero, makes the save fail with code "conflict" if
// the file changed since it was read.
type FileWriteReq struct {
	Path          string `json:"path"`
	Content       string `json:"content"`
	Create        bool   `json:"create"`
	ExpectMTimeMs int64  `json:"expect_mtime_ms"`
}

type FileRenameReq struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// FileTransferReq copies or moves Sources into the directory Dest. Without
// Overwrite an existing name in Dest fails with code "exists".
type FileTransferReq struct {
	Sources   []string `json:"sources"`
	Dest      string   `json:"dest"`
	Overwrite bool     `json:"overwrite"`
}

// FileDeleteReq moves Paths to the recycle bin, or deletes them for good
// with Permanent.
type FileDeleteReq struct {
	Paths     []string `json:"paths"`
	Permanent bool     `json:"permanent"`
}

// FileChmodReq.Mode is octal, three or four digits ("755", "0644").
type FileChmodReq struct {
	Paths     []string `json:"paths"`
	Mode      string   `json:"mode"`
	Recursive bool     `json:"recursive"`
}

// FileChownReq.Owner is one of the names Files.Owners returns; the group
// becomes that user's own group.
type FileChownReq struct {
	Paths     []string `json:"paths"`
	Owner     string   `json:"owner"`
	Recursive bool     `json:"recursive"`
}

// FileExtractReq unpacks the .zip or .tar.gz at Path into the directory
// Dest (created if missing). Without Overwrite, existing files are kept and
// listed in Skipped.
type FileExtractReq struct {
	Path      string `json:"path"`
	Dest      string `json:"dest"`
	Overwrite bool   `json:"overwrite"`
}

// FileExtractResp: Files is how many files the archive holds, Written how
// many of them were written; Made says what that did to the entries right in
// Dest (at most 5000).
type FileExtractResp struct {
	Files   int        `json:"files"`
	Written int        `json:"written"`
	Skipped []string   `json:"skipped"`
	Made    []FileMade `json:"made"`
}

// FileMade is an entry an extraction wrote. Kind is "new", "replaced" (a file
// that was there) or "changed" (a directory that was there, with something
// new or replaced below it).
type FileMade struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

// FileCompressReq packs Paths into the new archive Dest, whose name must end
// in .zip or .tar.gz.
type FileCompressReq struct {
	Paths []string `json:"paths"`
	Dest  string   `json:"dest"`
}

// FileSearchReq looks for names containing Query (case-insensitive) under
// Path. At most 500 results.
type FileSearchReq struct {
	Path  string `json:"path"`
	Query string `json:"q"`
}

type FileSearchResp struct {
	Entries   []FileEntry `json:"entries"`
	Truncated bool        `json:"truncated"`
}

type FileSizeResp struct {
	Bytes int64 `json:"bytes"`
	Files int64 `json:"files"`
	Dirs  int64 `json:"dirs"`
	// Partial is set when counting stopped early (very large trees).
	Partial bool `json:"partial"`
}

type FileOwnersResp struct {
	Owners []string `json:"owners"`
}

type FileUploadResp struct {
	Entry FileEntry `json:"entry"`
}

// TrashItem is one entry in the recycle bin. Items older than 30 days are
// removed automatically.
type TrashItem struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	OrigDir string `json:"orig_dir"`
	Type    string `json:"type"`
	Size    int64  `json:"size"`
	Deleted int64  `json:"deleted"`
}

type TrashResp struct {
	Items []TrashItem `json:"items"`
}

// TrashIDReq names a bin entry. Restoring fails with code "exists" if
// something now occupies the original path.
type TrashIDReq struct {
	ID string `json:"id"`
}

// FileEntryResp is the reply of operations that produce one entry.
type FileEntryResp struct {
	Entry FileEntry `json:"entry"`
}

// ---- services (MariaDB, Redis) ----

// Installing a service or backing up a database takes minutes, longer than
// an HTTP request may stay open, so such work runs as a background job and
// the page follows its log.
const (
	MServicesList   = "Services.List"    // GET  /api/services
	MServiceInstall = "Services.Install" // POST /api/services/{name}/install
	MServiceAction  = "Services.Action"  // POST /api/services/{name}/action
	MServiceUpgrade = "Services.Upgrade" // POST /api/services/{name}/upgrade
	MJobGet         = "Jobs.Get"         // GET  /api/jobs/{id}?after=

	MMariaDB         = "MariaDB.Status"   // GET  /api/mariadb
	MMariaDBCreate   = "MariaDB.Create"   // POST /api/mariadb/databases
	MMariaDBDrop     = "MariaDB.Drop"     // POST /api/mariadb/databases/delete
	MMariaDBPassword = "MariaDB.Password" // POST /api/mariadb/users/password
	// MMariaDBPasswordShow reads back the stored password of an account.
	MMariaDBPasswordShow = "MariaDB.PasswordShow"   // POST /api/mariadb/users/password/show
	MMariaDBBackup       = "MariaDB.Backup"         // POST /api/mariadb/backups
	MMariaDBBackups      = "MariaDB.Backups"        // GET  /api/mariadb/backups
	MMariaDBBDelete      = "MariaDB.BackupDelete"   // POST /api/mariadb/backups/delete
	MMariaDBRestore      = "MariaDB.Restore"        // POST /api/mariadb/backups/restore
	MMariaDBImport       = "MariaDB.Import"         // PUT  /api/mariadb/import?database=  (raw .sql or .sql.gz body)
	MMariaDBDownload     = "MariaDB.BackupDownload" // GET  /api/mariadb/backups/download?id=
	MMariaDBTune         = "MariaDB.Tune"           // POST /api/mariadb/tune

	MRedis         = "Redis.Status"   // GET  /api/redis
	MRedisSettings = "Redis.Settings" // POST /api/redis/settings
)

// Job is a background task. State is running, done or failed.
type Job struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`  // install, backup, restore, import
	Title    string `json:"title"` // Vietnamese, for display
	State    string `json:"state"`
	Started  int64  `json:"started"`
	Finished int64  `json:"finished"`
	Error    string `json:"error"`
}

// JobReq asks for a job's log lines from index After on.
type JobReq struct {
	ID    string `json:"id"`
	After int    `json:"after"`
}

// JobResp carries new log lines; Next is the After to ask for next time.
type JobResp struct {
	Job   Job      `json:"job"`
	Lines []string `json:"lines"`
	Next  int      `json:"next"`
}

// Service describes MariaDB or Redis on this server. State is active,
// inactive, failed or absent (not installed). Job is the running (or last)
// install job, if any.
type Service struct {
	Name      string `json:"name"` // mariadb, redis
	Title     string `json:"title"`
	Installed bool   `json:"installed"`
	Version   string `json:"version"`
	State     string `json:"state"`
	Listen    string `json:"listen"`
	MemoryMB  int    `json:"memory_mb"`
	Job       *Job   `json:"job,omitempty"`
	// Versions lists the release series that can be installed on this
	// machine (MariaDB: LTS series available for this Ubuntu release,
	// newest first; the first is the default). Empty for Redis, which
	// always gets the newest stable release.
	Versions []string `json:"versions"`
	// Series is the installed release series ("12.3"); Upgrades lists newer
	// series it can be upgraded to.
	Series   string   `json:"series"`
	Upgrades []string `json:"upgrades"`
	// Source says where the packages come from.
	Source string `json:"source"`
	// Enabled says whether the service starts at boot.
	Enabled bool `json:"enabled"`
	// LogSources lists what ServiceLogsReq.Source accepts.
	LogSources []string `json:"log_sources"`
	// DataDir is where the service keeps its data.
	DataDir string `json:"data_dir"`
}

type ServicesResp struct {
	Services []Service `json:"services"`
}

// ServiceReq names a service; Version picks the release series to install
// or upgrade to (MariaDB only; empty = the default).
type ServiceReq struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func (r *ServiceReq) SetName(n string) { r.Name = n }

// ServiceActionReq.Action is start, stop, restart, enable (start at boot)
// or disable (do not start at boot).
type ServiceActionReq struct {
	Name   string `json:"name"`
	Action string `json:"action"`
}

func (r *ServiceActionReq) SetName(n string) { r.Name = n }

type JobStartResp struct {
	Job Job `json:"job"`
}

// ---- slow queries ----

const (
	MMariaDBSlow  = "MariaDB.Slow"  // GET  /api/mariadb/slow?hours=
	MMariaDBIndex = "MariaDB.Index" // POST /api/mariadb/index (2FA re-check; a job)
)

// MariaDBSlowReq: the last Hours (1 to 168; 0 = 24).
type MariaDBSlowReq struct {
	Hours int `json:"hours"`
}

// MariaDBSlowQuery is one kind of query: Text has "?" for its values.
// Examined and Sent are rows on average. Columns: an index of Table that
// would help (none = no advice of that kind); Note says why.
type MariaDBSlowQuery struct {
	ID        string   `json:"id"`
	Database  string   `json:"database"`
	Text      string   `json:"text"`
	Count     int      `json:"count"`
	TotalSec  float64  `json:"total_sec"`
	AvgMs     float64  `json:"avg_ms"`
	MaxMs     float64  `json:"max_ms"`
	Examined  float64  `json:"examined"`
	Sent      float64  `json:"sent"`
	FullScan  bool     `json:"full_scan"`
	Last      int64    `json:"last"`
	Table     string   `json:"table"`
	TableRows int64    `json:"table_rows"`
	Columns   []string `json:"columns"`
	Note      string   `json:"note"`
}

// MariaDBSlowResp. On: slow queries are logged; LimitMs: from how long on.
// Total: kinds of query found, also those not listed.
type MariaDBSlowResp struct {
	On      bool               `json:"on"`
	LimitMs float64            `json:"limit_ms"`
	Total   int                `json:"total"`
	Queries []MariaDBSlowQuery `json:"queries"`
	Job     *Job               `json:"job"` // the latest index being made
}

// MariaDBIndexReq makes an index.
type MariaDBIndexReq struct {
	Database string   `json:"database"`
	Table    string   `json:"table"`
	Columns  []string `json:"columns"`
}

// ---- MariaDB ----

// MariaDBDatabase is one application database. Users are the accounts
// granted access to it.
type MariaDBDatabase struct {
	Name   string   `json:"name"`
	Bytes  int64    `json:"bytes"`
	Tables int      `json:"tables"`
	Users  []string `json:"users"`
}

// MariaDBUser is an account (always @localhost: the server only listens on
// 127.0.0.1 and the unix socket).
type MariaDBUser struct {
	Name      string   `json:"name"`
	Databases []string `json:"databases"`
	// PasswordSaved: the panel keeps this account's password (sealed) and
	// can show it again with MariaDB.PasswordShow. False for accounts made
	// outside the panel or before it kept passwords.
	PasswordSaved bool `json:"password_saved"`
}

// MariaDBTuning shows the main settings the panel derived for this VPS.
type MariaDBTuning struct {
	BufferPoolMB   int `json:"buffer_pool_mb"`
	LogFileMB      int `json:"log_file_mb"`
	MaxConnections int `json:"max_connections"`
	TmpTableMB     int `json:"tmp_table_mb"`
}

type MariaDBStatus struct {
	Installed bool              `json:"installed"`
	Running   bool              `json:"running"`
	Version   string            `json:"version"`
	Socket    string            `json:"socket"`
	Port      int               `json:"port"`
	Tuning    MariaDBTuning     `json:"tuning"`
	Databases []MariaDBDatabase `json:"databases"`
	Users     []MariaDBUser     `json:"users"`
}

// MariaDBCreateReq creates a database and, unless User is empty, an account
// with full rights on it only. An empty Password means "generate one".
// Names: letters, digits and _ (database up to 64, user up to 32).
type MariaDBCreateReq struct {
	Database string `json:"database"`
	User     string `json:"user"`
	Password string `json:"password"`
}

// MariaDBCreateResp returns the password of a new account. The panel also
// keeps it, sealed, for MariaDB.PasswordShow.
type MariaDBCreateResp struct {
	Database string `json:"database"`
	User     string `json:"user"`
	Password string `json:"password"`
}

// MariaDBDropReq deletes a database; with DropUsers, the accounts that only
// had access to it are deleted too.
type MariaDBDropReq struct {
	Database  string `json:"database"`
	DropUsers bool   `json:"drop_users"`
}

// MariaDBPasswordReq sets a new password (empty = generate one).
type MariaDBPasswordReq struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

type MariaDBPasswordResp struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

// MariaDBUserReq names one account.
type MariaDBUserReq struct {
	User string `json:"user"`
}

type MariaDBDatabaseReq struct {
	Database string `json:"database"`
}

// MariaDBBackup is one compressed dump. ID is the file name.
type MariaDBBackup struct {
	ID       string `json:"id"`
	Database string `json:"database"`
	Bytes    int64  `json:"bytes"`
	Time     int64  `json:"time"`
	Auto     bool   `json:"auto"`
	// Task is the scheduled backup task that made it (0: made by hand or
	// by the daily backup of older versions).
	Task int64 `json:"task"`
}

// MariaDBBackupsResp lists backups, newest first. Automatic backups of
// every database run daily at about 03:00 and the last KeepDays are kept.
type MariaDBBackupsResp struct {
	Backups  []MariaDBBackup `json:"backups"`
	KeepDays int             `json:"keep_days"`
}

type MariaDBBackupIDReq struct {
	ID string `json:"id"`
}

// MariaDBRestoreReq loads a backup into Database (which must exist).
type MariaDBRestoreReq struct {
	ID       string `json:"id"`
	Database string `json:"database"`
}

// ---- Redis ----

// RedisStatus. Password is shown so it can be copied into an app's config;
// with PasswordEnabled false Redis accepts any local client.
type RedisStatus struct {
	Installed       bool    `json:"installed"`
	Running         bool    `json:"running"`
	Version         string  `json:"version"`
	Flavor          string  `json:"flavor"` // redis or valkey
	Listen          string  `json:"listen"`
	PasswordEnabled bool    `json:"password_enabled"`
	Password        string  `json:"password"`
	MaxMemoryMB     int     `json:"maxmemory_mb"`
	Policy          string  `json:"policy"`
	UsedMemoryMB    float64 `json:"used_memory_mb"`
	Keys            int64   `json:"keys"`
}

// RedisSettingsReq. Policy is one of noeviction, allkeys-lru,
// volatile-lru, allkeys-lfu, volatile-lfu, volatile-ttl.
type RedisSettingsReq struct {
	PasswordEnabled bool   `json:"password_enabled"`
	NewPassword     bool   `json:"new_password"`
	MaxMemoryMB     int    `json:"maxmemory_mb"`
	Policy          string `json:"policy"`
}

// ---- app management (logs, configuration, uninstall) ----

const (
	MServiceLogs      = "Services.Logs"      // GET  /api/services/{name}/logs?source=&lines=&after=
	MServiceConfig    = "Services.Config"    // GET  /api/services/{name}/config
	MServiceConfigSet = "Services.ConfigSet" // POST /api/services/{name}/config
	MServiceUninstall = "Services.Uninstall" // POST /api/services/{name}/uninstall
)

// ServiceLogsReq. Source is one of the service's LogSources (see
// ServiceInfo): "journal" (systemd: start, stop, crashes and what the
// server prints), "slow" (MariaDB slow query log) or "file" (Redis log
// file). Pass the previous reply's Cursor as After to get only new lines.
type ServiceLogsReq struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Lines  int    `json:"lines"`
	After  string `json:"after"`
}

// ServiceLogsResp reuses LogEntry. Lines read from a file have Time 0 when
// the line carries no timestamp the panel understands.
type ServiceLogsResp struct {
	Entries []LogEntry `json:"entries"`
	Cursor  string     `json:"cursor"`
}

// ConfigParam is one tunable setting. Auto is the value the panel computes
// for this VPS; Value is the administrator's override ("" = use Auto).
// Type is "int" (with Min/Max and Unit), "bool" ("on"/"off") or "enum"
// (one of Options).
type ConfigParam struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Help    string   `json:"help"`
	Type    string   `json:"type"`
	Unit    string   `json:"unit"`
	Min     int      `json:"min"`
	Max     int      `json:"max"`
	Options []string `json:"options"`
	Auto    string   `json:"auto"`
	Value   string   `json:"value"`
}

// ServiceConfig is a service's configuration page. Custom is extra raw
// configuration the administrator maintains (CustomPath says where it
// lives); it is read before the panel's own file, so the form's values and
// the panel's security settings always win. Effective is the panel's
// generated file, shown read-only.
type ServiceConfig struct {
	Params        []ConfigParam `json:"params"`
	Custom        string        `json:"custom"`
	CustomPath    string        `json:"custom_path"`
	CustomHelp    string        `json:"custom_help"`
	Effective     string        `json:"effective"`
	EffectivePath string        `json:"effective_path"`
}

// ServiceConfigSetReq. Values maps Key -> value; "" (or a missing key)
// means automatic. Applying restarts the service; if it does not come back,
// the previous configuration is restored.
type ServiceConfigSetReq struct {
	Name   string            `json:"name"`
	Values map[string]string `json:"values"`
	Custom string            `json:"custom"`
}

func (r *ServiceConfigSetReq) SetName(n string) { r.Name = n }

// ServiceUninstallReq. Without KeepData the service's data directory is
// deleted too (MariaDB: every database; a last backup of each is taken
// first and kept with the other backups).
type ServiceUninstallReq struct {
	Name     string `json:"name"`
	KeepData bool   `json:"keep_data"`
}

func (r *ServiceUninstallReq) SetName(n string) { r.Name = n }

// ---- health: problems, attacks and history ----

const (
	MHealth          = "Health.Status"    // GET /api/health
	MHealthIncidents = "Health.Incidents" // GET /api/health/incidents?before=&limit=
	MHealthHistory   = "Health.History"   // GET /api/health/history?range=6h|24h|7d|30d
	MHealthFix       = "Health.Fix"       // POST /api/health/fix {id}
	MHealthIgnore    = "Health.Ignore"    // POST /api/health/ignore (2FA re-check)
	MAlerts          = "Alerts.Get"       // GET  /api/alerts
	MAlertsSet       = "Alerts.Set"       // POST /api/alerts (2FA re-check)
	MAlertsTest      = "Alerts.Test"      // POST /api/alerts/test (2FA re-check)
	MAlertsChats     = "Alerts.Chats"     // POST /api/alerts/telegram-chats (2FA re-check)
)

// ---- the board: everything the overview page watches ----

const (
	MBoard       = "Monitor.Board"      // GET /api/monitor/board?range=1h|24h|7d|30d
	MWatchItem   = "Monitor.Item"       // GET /api/monitor/item?kind=site|project&name=&range=
	MWatchUsage  = "Monitor.Usage"      // GET /api/monitor/usage?from=&to=
	MIncident    = "Health.Incident"    // GET /api/health/incident?id=
	MIncidentLog = "Health.IncidentLog" // GET /api/health/incident/log?id=
	MAlertPlan   = "Alerts.Plan"        // GET  /api/alerts/plan
	MAlertPlanTo = "Alerts.PlanSet"     // POST /api/alerts/plan (2FA re-check)
	MReport      = "Alerts.Report"      // GET  /api/alerts/report?kind=daily|weekly
	MReportSend  = "Alerts.ReportSend"  // POST /api/alerts/report {kind} (2FA re-check)
)

// WatchSeries: a website's or project's lines, one value per StepSec from
// T[0] on; null = nothing was kept then. Req is requests per minute, Err4 and
// Err5 the share of such answers in percent, MS the average response time,
// CPU percent of one core and Mem MB.
type WatchSeries struct {
	StepSec int        `json:"step_sec"`
	T       []int64    `json:"t"`
	Req     []*float64 `json:"req"`
	Err4    []*float64 `json:"err4"`
	Err5    []*float64 `json:"err5"`
	MS      []*float64 `json:"ms"`
	CPU     []*float64 `json:"cpu"`
	Mem     []*float64 `json:"mem"`
}

type WatchItemReq struct {
	Kind  string `json:"kind"` // site, project
	Name  string `json:"name"`
	Range string `json:"range"`
}

// WatchItem is all that is known of one website or project over a time.
// UsedBy: whose CPU and memory the lines are ("" = its own; a website's
// project); HasUse: there is any to tell. A project's requests are those of
// its websites.
type WatchItem struct {
	WatchSeries
	Item      BoardItem    `json:"item"`
	UsedBy    string       `json:"used_by"`
	HasUse    bool         `json:"has_use"`
	MemMax    int          `json:"mem_max_mb"`
	Uptime    []WatchUp    `json:"uptime"` // today, 7 and 30 days
	Events    []BoardEvent `json:"events"`
	Incidents []Incident   `json:"incidents"` // 30 days
	Since     int64        `json:"since"`
}

// WatchUp: percent up over Days (-1 = not watched) and the minutes down.
type WatchUp struct {
	Days int     `json:"days"`
	Up   float64 `json:"up"`
	Down int     `json:"down_min"`
}

// WatchUsageReq: From and To in Unix seconds.
type WatchUsageReq struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

// WatchUsage: who used the server over a time, the most CPU first. CPU and
// Mem are the whole server's averages in percent.
type WatchUsage struct {
	From  int64       `json:"from"`
	To    int64       `json:"to"`
	Cores int         `json:"cores"`
	CPU   *float64    `json:"cpu"`
	Mem   *float64    `json:"mem"`
	Load  *float64    `json:"load"`
	Items []WatchUser `json:"items"`
	Since int64       `json:"since"`
}

// WatchUser. CPU is percent of one core (-1 = not known: a website served by
// nginx or a project), CPUMax its busiest minutes; WorkSec is how long
// its visitors waited for answers, all together.
type WatchUser struct {
	Kind    string   `json:"kind"` // site, project, service
	Name    string   `json:"name"`
	Title   string   `json:"title"`
	Type    string   `json:"type"`
	Project string   `json:"project"`
	Domains []string `json:"domains"`
	Req     float64  `json:"req"` // per minute
	Err     float64  `json:"err"`
	MS      int      `json:"ms"` // -1 = none timed
	WorkSec int      `json:"work_sec"`
	CPU     float64  `json:"cpu"`
	CPUMax  float64  `json:"cpu_max"`
	MemMB   float64  `json:"mem_mb"`
}

type IncidentReq struct {
	ID int64 `json:"id"`
}

// IncidentDetail gathers what surrounds an incident: Changes were made in
// the hour before it, Events happened from then until its end, Users are who
// used the server the most meanwhile. Kind and Name are "" when it is not
// about a website or project. BadReq: 5xx answers during it.
type IncidentDetail struct {
	Incident
	Detail   string       `json:"detail"`
	Hint     string       `json:"hint"`
	Link     string       `json:"link"`
	Told     int64        `json:"told"`
	Kind     string       `json:"kind"`
	Name     string       `json:"name"`
	Sites    []string     `json:"sites"` // the domains touched
	Project  string       `json:"project"`
	BadReq   int          `json:"bad_req"`
	MemMax   int          `json:"mem_max_mb"`
	Series   WatchSeries  `json:"series"`
	HostCPU  []*float64   `json:"host_cpu"`
	HostMem  []*float64   `json:"host_mem"`
	Changes  []BoardEvent `json:"changes"`
	Events   []BoardEvent `json:"events"`
	Usage    WatchUsage   `json:"usage"`
	Again    int          `json:"again"` // the same problem in the 30 days before
	HasLog   bool         `json:"has_log"`
	Ignored  bool         `json:"ignored"`
	Resolved bool         `json:"resolved"`
}

type IncidentLogResp struct {
	From    int64            `json:"from"`
	To      int64            `json:"to"`
	Entries []SystemLogEntry `json:"entries"`
}

// AlertPlan: the administrator's own thresholds, when to keep quiet, what is
// under maintenance and the reports. Now and Zone are the server's clock.
type AlertPlan struct {
	Rules       []AlertRule   `json:"rules"`
	Quiet       QuietHours    `json:"quiet"`
	Maintenance []Maintenance `json:"maintenance"`
	Daily       bool          `json:"daily"`
	Weekly      bool          `json:"weekly"`
	Weekday     int           `json:"weekday"` // of the weekly report; 0 = Sunday
	Hour        int           `json:"hour"`    // of both reports
	Now         int64         `json:"now"`
	Zone        string        `json:"zone"`
	Clock       string        `json:"clock"`    // hh:mm there
	Channels    []string      `json:"channels"` // those that are on
}

// AlertRule watches Metric over the last Minutes. Metric: ms (average
// response time above Value), err (5xx answers above Value percent), req
// (more than Value requests per minute) and none (no request) for websites;
// cpu (percent of one core) and mem (percent of its limit) for projects; cpu,
// mem and disk (percent) for the server. Scope: sites, projects, vps,
// site:<name> or project:<name>. Channel: "" (all), telegram, email.
type AlertRule struct {
	ID      string  `json:"id"`
	On      bool    `json:"on"`
	Metric  string  `json:"metric"`
	Scope   string  `json:"scope"`
	Value   float64 `json:"value"`
	Minutes int     `json:"minutes"`
	Level   string  `json:"level"`
	Channel string  `json:"channel"`
}

// QuietHours: from From to To (hh:mm, the server's clock) only what is
// critical is sent.
type QuietHours struct {
	On   bool   `json:"on"`
	From string `json:"from"`
	To   string `json:"to"`
}

// Maintenance: nothing is sent about Targets (site:<name>, project:<name>;
// none = everything) until Until, and the time does not count as down.
type Maintenance struct {
	ID      string   `json:"id"`
	Targets []string `json:"targets"`
	From    int64    `json:"from"`
	Until   int64    `json:"until"`
	Note    string   `json:"note"`
}

type ReportReq struct {
	Kind string `json:"kind"` // daily, weekly
}

type Report struct {
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

type BoardReq struct {
	Range string `json:"range"`
}

// Board. The series have one value per StepSec from T[0] on; null = nothing
// was kept then. Req is requests per minute over all websites, Err the share
// of 5xx answers in percent, MS the average response time. Now and Before
// are the last five minutes and the same time a day earlier.
type Board struct {
	StepSec int          `json:"step_sec"`
	T       []int64      `json:"t"`
	Req     []*float64   `json:"req"`
	Err     []*float64   `json:"err"`
	MS      []*float64   `json:"ms"`
	CPU     []*float64   `json:"cpu"`
	Mem     []*float64   `json:"mem"`
	Disk    []*float64   `json:"disk"`
	Now     BoardFigures `json:"now"`
	Before  BoardFigures `json:"before"`
	Items   []BoardItem  `json:"items"`
	Events  []BoardEvent `json:"events"`
	Since   int64        `json:"since"` // when websites and projects began to be kept
}

type BoardFigures struct {
	Req  *float64 `json:"req"`
	Err  *float64 `json:"err"`
	MS   *float64 `json:"ms"`
	CPU  *float64 `json:"cpu"`
	Mem  *float64 `json:"mem"`
	Disk *float64 `json:"disk"`
}

// BoardItem is a website or a project now. State: ok, warn, crit, paused
// (a website), stopped (a project the administrator stopped) or unknown (not
// opened yet, or only a wildcard name). Problem: what is wrong. Days: percent
// of each of the last 30 days it was up, the last one today; -1 = not
// watched. Up: over all of them, -1 = not watched. Req and CPU are -1 when
// there is none to tell.
type BoardItem struct {
	Kind    string    `json:"kind"` // site, project
	Name    string    `json:"name"`
	Title   string    `json:"title"`
	Type    string    `json:"type"`    // the website's kind, or the project's runtime
	Project string    `json:"project"` // the project behind a website
	Domains []string  `json:"domains"` // of a project: its websites' names
	State   string    `json:"state"`
	Problem string    `json:"problem"`
	Days    []float64 `json:"days"`
	Up      float64   `json:"up"`
	Req     float64   `json:"req"` // per minute, last five minutes
	Err     float64   `json:"err"` // percent
	MS      int       `json:"ms"`
	CPU     float64   `json:"cpu"` // percent of one core
	MemMB   float64   `json:"mem_mb"`
	MemMax  int       `json:"mem_max_mb"`
	Maint   int64     `json:"maint"` // under maintenance until then; 0 = not
}

// BoardEvent: something the administrator did (Kind "audit": Action, Target,
// Detail, Actor) or a problem (Kind "problem", or "solved" when it ended:
// Target is the place, Detail the title, Level).
type BoardEvent struct {
	T      int64  `json:"t"`
	Kind   string `json:"kind"`
	Action string `json:"action"`
	Target string `json:"target"`
	Detail string `json:"detail"`
	Actor  string `json:"actor"`
	Level  string `json:"level"`
	ID     int64  `json:"id"` // of the incident
}

// HealthIgnoreReq hides problems (On) for Hours (0 = until they are watched
// again), or watches them again.
type HealthIgnoreReq struct {
	Keys  []string `json:"keys"`
	On    bool     `json:"on"`
	Hours int      `json:"hours"`
}

// AlertsConf is where problems are sent. The token and the password only
// ever come in (empty = keep the stored one); the Has fields say whether
// there is one. Level: warn (everything) or crit. Resolved: also tell when
// a problem is over. LastError: why the last message did not get through.
type AlertsConf struct {
	TelegramOn       bool   `json:"telegram_on"`
	TelegramToken    string `json:"telegram_token,omitempty"`
	TelegramHasToken bool   `json:"telegram_has_token"`
	TelegramChat     string `json:"telegram_chat"`
	TelegramChatName string `json:"telegram_chat_name"`
	EmailOn          bool   `json:"email_on"`
	SMTPHost         string `json:"smtp_host"`
	SMTPPort         int    `json:"smtp_port"`
	SMTPUser         string `json:"smtp_user"`
	SMTPPass         string `json:"smtp_pass,omitempty"`
	SMTPHasPass      bool   `json:"smtp_has_pass"`
	EmailFrom        string `json:"email_from"` // "" = SMTPUser
	EmailTo          string `json:"email_to"`   // separated by commas
	Level            string `json:"level"`
	Resolved         bool   `json:"resolved"`
	LastSent         int64  `json:"last_sent"`
	LastError        string `json:"last_error"`
}

type AlertsTestReq struct {
	Channel string `json:"channel"` // telegram, email
	AlertsConf
}

// AlertsChatsResp: who wrote to the bot (its name is Bot) lately.
type AlertsChatsResp struct {
	Bot   string       `json:"bot"`
	Chats []AlertsChat `json:"chats"`
}

type AlertsChat struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// HealthFix is a repair the panel can run itself for a check: ID names one
// of a fixed list of actions in the core (never a command line), Command is
// what it amounts to, shown next to the hint.
type HealthFix struct {
	ID      string `json:"id"`
	Command string `json:"command"`
	// Confirm, when set, is asked before running.
	Confirm string `json:"confirm,omitempty"`
}

type HealthFixReq struct {
	ID string `json:"id"`
}

// HealthCheck is one thing the panel watches. Level is ok, info, warn or
// crit. Where names the place ("Ổ đĩa /", "MariaDB", "Project shop"); Link
// is the panel page where it can be dealt with.
type HealthCheck struct {
	Key    string `json:"key"`
	Group  string `json:"group"` // system, services, mariadb, redis, web, tasks, security
	Where  string `json:"where"`
	Title  string `json:"title"`
	Level  string `json:"level"`
	Value  string `json:"value"`
	Detail string `json:"detail"`
	Hint   string `json:"hint"`
	Link   string `json:"link"`
	// Fix, when not nil, is a repair the panel can run (button "Chạy ngay").
	Fix *HealthFix `json:"fix,omitempty"`
	// Since is when the current problem started (0 when ok).
	Since int64 `json:"since"`
	// Incident is the number of the incident it opened (0 = none).
	Incident int64 `json:"incident"`
	// Ignored: the administrator knows of it (IgnoredUntil: 0 = for good).
	Ignored      bool  `json:"ignored,omitempty"`
	IgnoredUntil int64 `json:"ignored_until,omitempty"`
	// Signs name each thing found when a check covers several, so that a
	// new one is noticed beside a known one (nil = the title is the sign).
	Signs []string `json:"-"`
}

// Attacker is one address that failed to sign in or probed the panel.
type Attacker struct {
	IP       string `json:"ip"`
	Panel    int    `json:"panel"`  // failed panel sign-ins
	SSH      int    `json:"ssh"`    // failed SSH connections
	Probes   int    `json:"probes"` // requests for paths that do not exist
	Banned   bool   `json:"banned"`
	LastSeen int64  `json:"last_seen"`
}

// Attacks summarises the last 24 hours.
type Attacks struct {
	PanelFails      int        `json:"panel_fails"`
	SSHFails        int        `json:"ssh_fails"`
	Probes          int        `json:"probes"`
	Bans            int        `json:"bans"`     // active now
	NewBans         int        `json:"new_bans"` // in the last 24 hours
	Top             []Attacker `json:"top"`      // worst first
	SSHPasswordAuth bool       `json:"ssh_password_auth"`
}

type HealthResp struct {
	CheckedAt int64         `json:"checked_at"`
	Level     string        `json:"level"` // worst level of all checks
	Checks    []HealthCheck `json:"checks"`
	Attacks   Attacks       `json:"attacks"`
}

// Incident is a period during which a check was warn or crit. Ended is 0
// while it lasts.
type Incident struct {
	ID      int64  `json:"id"`
	Key     string `json:"key"`
	Level   string `json:"level"` // the worst reached
	Where   string `json:"where"`
	Title   string `json:"title"`
	Value   string `json:"value"`
	Started int64  `json:"started"`
	Ended   int64  `json:"ended"`
}

type IncidentsReq struct {
	Before int64 `json:"before"` // id; 0 = newest
	Limit  int   `json:"limit"`
}

type IncidentsResp struct {
	Incidents []Incident `json:"incidents"`
}

type HealthHistoryReq struct {
	Range string `json:"range"`
}

// HealthHistory is columnar like HistoryResp, one row per StepSec. Rates
// are bytes per second; Fails counts failed sign-ins (panel and SSH) per
// step; DBConns is MariaDB's connections in use, RedisMem Redis's memory as
// a percentage of its limit (-1 when not installed).
type HealthHistory struct {
	StepSec   int       `json:"step_sec"`
	T         []int64   `json:"t"`
	CPU       []float64 `json:"cpu"`
	Mem       []float64 `json:"mem"`
	Swap      []float64 `json:"swap"`
	Load      []float64 `json:"load"`
	Disk      []float64 `json:"disk"`
	Rx        []float64 `json:"rx"`
	Tx        []float64 `json:"tx"`
	DiskRead  []float64 `json:"disk_read"`
	DiskWrite []float64 `json:"disk_write"`
	DBConns   []float64 `json:"db_conns"`
	RedisMem  []float64 `json:"redis_mem"`
	Fails     []float64 `json:"fails"`
}

// ---- updating the panel itself ----

const (
	MUpdateStatus   = "Update.Status"   // GET  /api/update?refresh=1
	MUpdateApply    = "Update.Apply"    // POST /api/update/apply
	MUpdateSettings = "Update.Settings" // POST /api/update/settings
)

type UpdateStatusReq struct {
	// Refresh asks the release source now instead of using the last
	// answer (kept six hours).
	Refresh bool `json:"refresh"`
}

// UpdateSettings: with Auto, a newer release is installed by itself once a
// day at Hour (0-23, server time). Off by default.
type UpdateSettings struct {
	Auto bool `json:"auto"`
	Hour int  `json:"hour"`
}

// UpdateResult is the outcome of the last update. Finished is 0 while it
// runs; RolledBack means it failed and the previous version is back.
type UpdateResult struct {
	From       string `json:"from"`
	To         string `json:"to"`
	Actor      string `json:"actor"`
	Started    int64  `json:"started"`
	Finished   int64  `json:"finished"`
	OK         bool   `json:"ok"`
	Error      string `json:"error"`
	RolledBack bool   `json:"rolled_back"`
}

// UpdateStatus. Current is this build's version ("0.4.0"); Latest the newest
// release's tag ("v0.5.0", "" when unknown). Supported is false where the
// panel cannot update itself (development build, binary not installed by the
// installer); Reason then says why.
type UpdateStatus struct {
	Current    string         `json:"current"`
	Latest     string         `json:"latest"`
	Available  bool           `json:"available"`
	CheckedAt  int64          `json:"checked_at"`
	CheckError string         `json:"check_error"`
	Page       string         `json:"page"`
	Source     string         `json:"source"`
	Supported  bool           `json:"supported"`
	Reason     string         `json:"reason"`
	Settings   UpdateSettings `json:"settings"`
	Job        *Job           `json:"job"`
	Last       *UpdateResult  `json:"last"`
	// InProgress: an update was handed to the restart step and has not
	// reported back yet (the panel restarts during it).
	InProgress bool `json:"in_progress"`
}

// UpdateApplyReq.Version is the tag the user was shown ("v0.5.0"); it must
// be the newest release.
type UpdateApplyReq struct {
	Version string `json:"version"`
}

// ---- logs: the system journal and the panel's own requests ----

const (
	MLogsSystem   = "Logs.System"   // GET /api/logs/system?source=&unit=&priority=&q=&lines=&after=
	MLogsUnits    = "Logs.Units"    // GET /api/logs/units
	MLogsRequests = "Logs.Requests" // GET /api/logs/requests?q=&lines=&after=
)

// SystemLogsReq. Source: "all" (default), "kernel", "auth" (SSH, sudo, su,
// logins) or "unit" (with Unit, one of Logs.Units). Priority "" = every
// level, "0".."7" = that level and more severe (3 = errors, 4 = warnings).
// Query is plain text (not a pattern), matched without case. After is the
// cursor of a previous answer: only newer lines.
type SystemLogsReq struct {
	Source   string `json:"source"`
	Unit     string `json:"unit"`
	Priority string `json:"priority"`
	Query    string `json:"q"`
	Lines    int    `json:"lines"`
	After    string `json:"after"`
}

// SystemLogEntry. Time is in milliseconds. Unit is the systemd unit when
// known; Ident the program that wrote the line.
type SystemLogEntry struct {
	Time     int64  `json:"time"`
	Priority int    `json:"priority"`
	Unit     string `json:"unit"`
	Ident    string `json:"ident"`
	PID      int    `json:"pid"`
	Message  string `json:"message"`
}

type SystemLogsResp struct {
	Entries []SystemLogEntry `json:"entries"`
	Cursor  string           `json:"cursor"`
}

// LogUnit is a unit offered in the filter. Group: "Panel", "Ứng dụng",
// "Project", "Hệ thống".
type LogUnit struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Group string `json:"group"`
}

type LogUnitsResp struct {
	Units []LogUnit `json:"units"`
}

// RequestLogsReq. Query matches the path, the address or the status.
type RequestLogsReq struct {
	Query string `json:"q"`
	Lines int    `json:"lines"`
	After string `json:"after"`
}

// RequestLogEntry is one request to the panel. Only changes (POST, PUT…)
// and failed requests are logged; successful page and data loads are not.
type RequestLogEntry struct {
	Time   int64  `json:"time"` // milliseconds
	Method string `json:"method"`
	Path   string `json:"path"`
	Status int    `json:"status"`
	IP     string `json:"ip"`
	Ms     int64  `json:"ms"`
}

type RequestLogsResp struct {
	Entries []RequestLogEntry `json:"entries"`
	Cursor  string            `json:"cursor"`
}

// ---- the root account ----

const (
	MRootInfo     = "System.RootInfo"     // GET  /api/system/root
	MRootPassword = "System.RootPassword" // POST /api/system/root/password
)

// RootInfo. Status: "P" usable password, "L" locked, "NP" no password.
// Changed: day of the last change (unix s at midnight, 0 = unknown).
// SSHRootLogin is sshd's PermitRootLogin (yes, prohibit-password, no…);
// SSHPasswordAuth whether sshd accepts passwords at all.
type RootInfo struct {
	Status          string `json:"status"`
	Changed         int64  `json:"changed"`
	SSHRootLogin    string `json:"ssh_root_login"`
	SSHPasswordAuth bool   `json:"ssh_password_auth"`
}

// RootPasswordReq: either a Password (12-128 characters, no control
// characters; under 20 characters it needs three of lower case, upper case,
// digits, symbols) or Generate.
type RootPasswordReq struct {
	Password string `json:"password"`
	Generate bool   `json:"generate"`
}

// RootPasswordResp.Password is filled only when generated: shown once.
type RootPasswordResp struct {
	Password string   `json:"password"`
	Info     RootInfo `json:"info"`
}

// ---- firewall rules ----

const (
	MFirewallRules    = "Firewall.Rules"    // GET  /api/firewall/rules
	MFirewallApply    = "Firewall.Apply"    // POST /api/firewall/rules
	MFirewallConfirm  = "Firewall.Confirm"  // POST /api/firewall/confirm
	MFirewallRollback = "Firewall.Rollback" // POST /api/firewall/rollback
	MFirewallBan      = "Firewall.Ban"      // POST /api/firewall/ban
)

// FirewallRule is an extra inbound rule: allow Proto Port[-PortEnd] from
// Source (address or CIDR; "" = anyone).
type FirewallRule struct {
	Proto   string `json:"proto"` // tcp, udp
	Port    int    `json:"port"`
	PortEnd int    `json:"port_end"` // 0 = single port
	Source  string `json:"source"`
	Comment string `json:"comment"`
}

// FirewallRules is the editable policy. SSHPorts and PanelPort are shown but
// not changed here (vpanel set-port and the SSH settings do that). PanelAllow:
// addresses allowed to reach the panel ([] = everyone). Deny: addresses
// dropped on every port, permanently. YourIP is the caller's address, so
// the page can warn before a change would lock it out. Pending: the last
// change is live but rolls back by itself at PendingUntil unless confirmed.
type FirewallRules struct {
	Active       bool           `json:"active"`
	SSHPorts     []int          `json:"ssh_ports"`
	PanelPort    int            `json:"panel_port"`
	WebPorts     []int          `json:"web_ports"`
	SSHRateLimit bool           `json:"ssh_rate_limit"`
	PanelAllow   []string       `json:"panel_allow"`
	Deny         []string       `json:"deny"`
	Extra        []FirewallRule `json:"extra"`
	YourIP       string         `json:"your_ip"`
	Pending      bool           `json:"pending"`
	PendingUntil int64          `json:"pending_until"`
}

// FirewallApplyReq replaces the editable part. The change applies at once
// and must be confirmed (Firewall.Confirm) within ConfirmSeconds, or it rolls
// back. Changes that would cut the caller off are refused.
type FirewallApplyReq struct {
	WebPorts     []int          `json:"web_ports"`
	SSHRateLimit bool           `json:"ssh_rate_limit"`
	PanelAllow   []string       `json:"panel_allow"`
	Deny         []string       `json:"deny"`
	Extra        []FirewallRule `json:"extra"`
}

// BanReq bans an address on every port for Hours (1-8760).
type BanReq struct {
	IP     string `json:"ip"`
	Hours  int    `json:"hours"`
	Reason string `json:"reason"`
}

// ---- attacking addresses ----

const (
	MAttackers         = "Security.Attackers"      // GET  /api/security/attackers?hours=&q=&limit=&offset=
	MAttackerDetail    = "Security.AttackerDetail" // GET  /api/security/attackers/detail?ip=&hours=
	MFirewallBanMany   = "Firewall.BanMany"        // POST /api/firewall/ban-many
	MFirewallUnbanMany = "Firewall.UnbanMany"      // POST /api/firewall/unban-many
	MFirewallBans      = "Firewall.Bans"           // GET  /api/firewall/bans?q=&limit=&offset=
)

// ---- automatic bans: thresholds ----

const (
	MGuardSettings    = "Security.GuardSettings"    // GET  /api/security/guard
	MGuardSettingsSet = "Security.GuardSettingsSet" // POST /api/security/guard (2FA)
)

// GuardRule: an address that fails Fails times within Window minutes is
// banned for Ban minutes; each repeat offence is banned for longer (4×, 24×,
// then 96× Ban, at most 30 days).
type GuardRule struct {
	Fails  int `json:"fails"`
	Window int `json:"window"`
	Ban    int `json:"ban"`
}

// GuardSettings: the rules for each kind of attack (1-3 each). Any rule
// that matches bans; when several do, the longest ban wins.
type GuardSettings struct {
	SSH   []GuardRule `json:"ssh"`
	Panel []GuardRule `json:"panel"`
	Probe []GuardRule `json:"probe"`
}

// GuardSettingsResp: the settings in force and the defaults.
type GuardSettingsResp struct {
	Settings GuardSettings `json:"settings"`
	Defaults GuardSettings `json:"defaults"`
}

// BansReq lists the bans in force, longest first. Query: part of the
// address or of the reason. Limit 1-200 (default 50).
type BansReq struct {
	Query  string `json:"q"`
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
}

// BansResp. Total is the number of bans matching (for paging); All the
// number in force.
type BansResp struct {
	Total int   `json:"total"`
	All   int   `json:"all"`
	Items []Ban `json:"items"`
}

// AttackersReq. Hours: 1, 24 (default), 168 or 720. Query: part of an
// address. Limit 1-200 (default 50).
type AttackersReq struct {
	Hours  int    `json:"hours"`
	Query  string `json:"q"`
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
}

// AttackerRow is one address that failed sign-ins or probed the server in
// the window. Panel: failed panel sign-ins; SSH: failed SSH connections;
// Probes: requests for the panel without the secret path; RateLimited:
// requests refused for coming too fast. Banned/BanUntil/BanReason describe
// a ban in force (BanSoft: sign-in refused but not firewalled). Admin: the
// administrator signed in from this address in the last 30 days (it is
// never banned automatically; banning it by hand is refused). Users: user
// names tried (panel and SSH); Paths: paths requested without the secret
// path. Both at most 8.
type AttackerRow struct {
	IP          string   `json:"ip"`
	Panel       int      `json:"panel"`
	SSH         int      `json:"ssh"`
	Probes      int      `json:"probes"`
	RateLimited int      `json:"rate_limited"`
	Total       int      `json:"total"`
	FirstSeen   int64    `json:"first_seen"`
	LastSeen    int64    `json:"last_seen"`
	Banned      bool     `json:"banned"`
	BanUntil    int64    `json:"ban_until"`
	BanReason   string   `json:"ban_reason"`
	BanSoft     bool     `json:"ban_soft"`
	Admin       bool     `json:"admin"`
	Users       []string `json:"users"`
	Paths       []string `json:"paths"`
}

// AttackersResp. Total is the number of addresses matching (for paging).
type AttackersResp struct {
	Total int           `json:"total"`
	Items []AttackerRow `json:"items"`
}

type AttackerDetailReq struct {
	IP    string `json:"ip"`
	Hours int    `json:"hours"`
}

// AttackerEvent. Kind: panel_fail (Detail: user name and reason),
// ssh_fail, entrance_probe, rate_limited, ban, ssh_login, ssh_spared,
// ban_spared (on the list of who is never banned, or a search engine).
type AttackerEvent struct {
	Time   int64  `json:"time"` // unix s
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
	Count  int    `json:"count"`
}

// AttackerDetail: the address's summary and its last 200 events, newest
// first.
type AttackerDetail struct {
	Row    AttackerRow     `json:"row"`
	Events []AttackerEvent `json:"events"`
}

// BanManyReq bans up to 200 addresses on every port for Hours (1-8760).
type BanManyReq struct {
	IPs    []string `json:"ips"`
	Hours  int      `json:"hours"`
	Reason string   `json:"reason"`
}

type UnbanManyReq struct {
	IPs []string `json:"ips"`
}

// BanResult says what happened to one address; Error explains a refusal
// (the caller's own address, an administrator's, invalid…).
type BanResult struct {
	IP    string `json:"ip"`
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

type BanManyResp struct {
	Done    int         `json:"done"`
	Results []BanResult `json:"results"`
}

// ---- websites (nginx) and their certificates ----

const (
	MSitesList   = "Sites.List"   // GET  /api/sites
	MSitesGet    = "Sites.Get"    // GET  /api/sites/{name}
	MSitesCreate = "Sites.Create" // POST /api/sites
	MSitesUpdate = "Sites.Update" // POST /api/sites/{name}
	MSitesDelete = "Sites.Delete" // POST /api/sites/{name}/delete
	MSitesSSL    = "Sites.SSL"    // POST /api/sites/{name}/ssl
	MSitesLogs   = "Sites.Logs"   // GET  /api/sites/{name}/logs?source=access|error&lines=&after=
	MSitesCheck  = "Sites.Check"  // GET  /api/sites/check?domain=
	// PHP websites: restart the website's php-fpm or empty its page cache
	// (Action "restart" | "purge"); give its folder back to its account
	// (2FA re-check: it changes owners of files).
	MSitesPHPAction = "Sites.PHPAction" // POST /api/sites/{name}/php
	MSitesFixPerms  = "Sites.FixPerms"  // POST /api/sites/{name}/fix-perms
)

// SitePHPActionReq. Action: "restart" or "purge" (the FastCGI cache).
type SitePHPActionReq struct {
	Name   string `json:"name"`
	Action string `json:"action"`
}

func (r *SitePHPActionReq) SetName(n string) { r.Name = n }

// SiteSettings is what the administrator sets. Kind: "static" (files from
// Root, inside /www/wwwroot; default /www/wwwroot/<first domain>), "proxy"
// (to Upstream, http(s)://host[:port][/path]) or "project" (to the Go
// project named Project, on 127.0.0.1 and its port). Name: lower case,
// digits, dashes (default: from the first domain). The first domain is the
// main one. ForceHTTPS and HSTS only apply once the site has a
// certificate. MaxBodyMB 0 = 64 MB; TimeoutSec 0 = 60 s (proxied
// requests); Streaming turns proxy buffering off (server-sent events, long
// polling); AllowHidden lets requests for hidden paths (/.env, /.git/…)
// through to the application, which are refused otherwise (proxied sites
// only: other kinds never serve them).
type SiteSettings struct {
	Name        string   `json:"name"`
	Domains     []string `json:"domains"`
	Kind        string   `json:"kind"`
	Root        string   `json:"root"`
	Upstream    string   `json:"upstream"`
	Project     string   `json:"project"`
	ForceHTTPS  bool     `json:"force_https"`
	HSTS        bool     `json:"hsts"`
	MaxBodyMB   int      `json:"max_body_mb"`
	TimeoutSec  int      `json:"timeout_sec"`
	Streaming   bool     `json:"streaming"`
	AllowHidden bool     `json:"allow_hidden"`
	// Kind "php": files from Root, .php run by the website's own php-fpm on
	// PHP (a minor version, "8.3"), as its own account. MaxBodyMB is also
	// PHP's upload limit, TimeoutSec its execution limit. PHPMemoryMB
	// (memory_limit per request) and PHPChildren (worker processes): 0 =
	// sized for the VPS. PHPAllowExec turns the dangerous functions (exec,
	// shell_exec, proc_open…) back on. FastCGICache caches pages for
	// anonymous visitors for CacheMinutes (0 = 10). NoExecDirs: folders,
	// relative to Root, where .php never runs, beside the usual upload
	// folders.
	PHP          string   `json:"php"`
	PHPMemoryMB  int      `json:"php_memory_mb"`
	PHPChildren  int      `json:"php_children"`
	PHPAllowExec bool     `json:"php_allow_exec"`
	FastCGICache bool     `json:"fastcgi_cache"`
	CacheMinutes int      `json:"cache_minutes"`
	NoExecDirs   []string `json:"noexec_dirs"`
}

func (s *SiteSettings) SetName(n string) { s.Name = n }

// SiteCert is a site's certificate. Mode: "" (none), "letsencrypt",
// "custom" (uploaded). Issuer is the issuing CA's name (for Let's Encrypt
// RSA keys: YR1 or YR2). RenewAt is when the panel plans to renew
// (letsencrypt); LastError/LastTry the last failed attempt. Test: issued
// by a CA other than Let's Encrypt's production one.
type SiteCert struct {
	Mode      string   `json:"mode"`
	Issuer    string   `json:"issuer"`
	IssuerOrg string   `json:"issuer_org"`
	Domains   []string `json:"domains"`
	NotBefore int64    `json:"not_before"`
	NotAfter  int64    `json:"not_after"`
	KeyType   string   `json:"key_type"`
	RenewAt   int64    `json:"renew_at"`
	LastError string   `json:"last_error"`
	LastTry   int64    `json:"last_try"`
	Email     string   `json:"email"`
	Test      bool     `json:"test"`
}

// Site. Target is what requests go to (the folder, or the upstream URL;
// for a project its 127.0.0.1 address). Job is the latest certificate job.
type Site struct {
	SiteSettings
	Target    string   `json:"target"`
	CreatedAt int64    `json:"created_at"`
	Cert      SiteCert `json:"cert"`
	Job       *Job     `json:"job"`
	// PHPState: PHP websites only.
	PHPState *SitePHP `json:"php_state,omitempty"`
	// RateLimit is set with Sites.RateLimit, apart from the settings.
	RateLimit SiteRateLimit `json:"rate_limit"`
	// CloudflareOnly is set with Sites.Cloudflare, apart from the settings.
	CloudflareOnly bool `json:"cloudflare_only"`
	// PausedAt: since when visitors only get a notice (0 = not paused).
	PausedAt int64 `json:"paused_at"`
	// DetachedAt: since when a project's website is off its project, kept
	// but answering with the same notice (0 = it is not).
	DetachedAt int64 `json:"detached_at"`
	// RedisPrefix: what the names of the website's Redis keys start with, as
	// the administrator set it.
	RedisPrefix string `json:"redis_prefix"`
}

const MSitesPause = "Sites.Pause" // POST /api/sites/{name}/pause (2FA re-check)

// SitePauseReq pauses a website or lets it run again.
type SitePauseReq struct {
	Name string `json:"name"`
	On   bool   `json:"on"`
}

const MSitesDetach = "Sites.Detach" // POST /api/sites/{name}/detach

// SiteDetachReq takes a website off its project or puts it back.
type SiteDetachReq struct {
	Name string `json:"name"`
	On   bool   `json:"on"`
}

func (r *SiteDetachReq) SetName(n string) { r.Name = n }

const (
	MSitesAPIRule = "Sites.APIRule" // POST /api/sites/api-rule (2FA re-check)
	MTrafficAPIs  = "Traffic.APIs"  // GET  /api/traffic/apis?name=&window=
)

// SiteAPIReq sets the level of one API of a website. Level: "" (none),
// "first" (the rest of the website gets at most Others requests at once, so
// that this one always finds room) or "limit" (PerMin requests a minute for
// each address, Conns at once for everybody; 0 = not limited).
type SiteAPIReq struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Level  string `json:"level"`
	PerMin int    `json:"per_min"`
	Conns  int    `json:"conns"`
	Others int    `json:"others"`
	// CacheSec keeps its answer for this many seconds for visitors who are
	// not signed in (0 = not kept), whatever its level.
	CacheSec int `json:"cache_sec"`
}

// SiteAPIResp tells whether the answer is really kept: "yes", "no" (Why
// says what the application does against it) or "" (not tried: the path has
// a changing part, or keeping was not asked for).
type SiteAPIResp struct {
	Kept string `json:"kept"`
	Why  string `json:"why"`
}

// TrafficAPI is one API ("/api/user/*") over the window. S4 leaves out the
// refused ones (S429). AvgMs: -1 = unknown. Load: its part (0-1) of the time
// spent answering. AtOnce: requests being answered at a time, on average.
type TrafficAPI struct {
	Path   string  `json:"path"`
	N      int     `json:"n"`
	S4     int     `json:"s4"`
	S5     int     `json:"s5"`
	S429   int     `json:"s429"`
	AvgMs  int     `json:"avg_ms"`
	Load   float64 `json:"load"`
	AtOnce float64 `json:"at_once"`
	Level  string  `json:"level"`
	PerMin int     `json:"per_min"`
	Conns  int     `json:"conns"`
	// CacheSec: see SiteAPIReq.
	CacheSec int `json:"cache_sec"`
}

// TrafficAPIs. Other: requests to APIs not listed. Others: the number of
// SiteAPIReq in force (0 = no API comes first). Locked: the website has its
// own nginx file, so no level can be set.
type TrafficAPIs struct {
	Window        int          `json:"window"`
	APIs          []TrafficAPI `json:"apis"`
	Other         int          `json:"other"`
	Others        int          `json:"others"`
	OthersDefault int          `json:"others_default"`
	Locked        bool         `json:"locked"`
}

const MSitesCloudflare = "Sites.Cloudflare" // POST /api/sites/cloudflare (2FA re-check)

// SiteCloudflareReq has several websites (Names) take visitors from
// Cloudflare only, or from everywhere again.
type SiteCloudflareReq struct {
	Names []string `json:"names"`
	On    bool     `json:"on"`
}

// SiteCloudflareResp. Problems: domains that do not go through Cloudflare;
// their websites were left as they are. Skipped: websites with their own
// nginx file.
type SiteCloudflareResp struct {
	Done     int                 `json:"done"`
	Skipped  int                 `json:"skipped"`
	Problems []CloudflareProblem `json:"problems"`
}

// CloudflareProblem. Addresses is where the domain leads ([] = it does not
// resolve).
type CloudflareProblem struct {
	Site      string   `json:"site"`
	Domain    string   `json:"domain"`
	Addresses []string `json:"addresses"`
}

// SiteRateLimit: nginx answers 429 to an address that makes more than Rate
// requests per second (0 = no limit), letting Burst through above that at
// once. An address refused BanAfter times within a minute (0 = never) is
// banned on every port for BanHours, longer each time it comes back.
type SiteRateLimit struct {
	Rate     int `json:"rate"`
	Burst    int `json:"burst"`
	BanAfter int `json:"ban_after"`
	BanHours int `json:"ban_hours"`
}

const MSitesRateLimit = "Sites.RateLimit" // POST /api/sites/rate-limit (2FA re-check)

// SiteRateReq sets one rule on several websites (Names).
type SiteRateReq struct {
	Names []string `json:"names"`
	SiteRateLimit
}

// SiteRateResp. Skipped: websites with their own nginx file, whose rule is
// kept but not written into it.
type SiteRateResp struct {
	Done    int `json:"done"`
	Skipped int `json:"skipped"`
}

// SitePHP is a PHP website's php-fpm: the PHP release, its account and
// service, the memory it uses and its limits as applied. CacheMB is the
// size of its page cache.
type SitePHP struct {
	Version       string `json:"version"`
	Installed     bool   `json:"installed"`
	User          string `json:"user"`
	Unit          string `json:"unit"`
	State         string `json:"state"`
	MemoryMB      int    `json:"memory_mb"`
	MemoryMaxMB   int    `json:"memory_max_mb"`
	MemoryLimitMB int    `json:"memory_limit_mb"`
	Children      int    `json:"children"`
	PM            string `json:"pm"`
	CacheMB       int    `json:"cache_mb"`
}

// SitePHPDefaults: the PHP versions installed (newest first) and the
// limits a new PHP website gets on this VPS.
type SitePHPDefaults struct {
	Versions      []string `json:"versions"`
	MemoryLimitMB int      `json:"memory_limit_mb"`
	Children      int      `json:"children"`
	PM            string   `json:"pm"`
	NoExecDirs    []string `json:"noexec_dirs"`
}

// WebServer is nginx's state for the Websites page. ServerIPs are this
// VPS's public addresses (for pointing DNS).
type WebServer struct {
	Installed bool     `json:"installed"`
	Running   bool     `json:"running"`
	Version   string   `json:"version"`
	ServerIPs []string `json:"server_ips"`
}

type SitesResp struct {
	Sites  []Site          `json:"sites"`
	Server WebServer       `json:"server"`
	PHP    SitePHPDefaults `json:"php"`
}

type SiteNameReq struct {
	Name string `json:"name"`
}

func (r *SiteNameReq) SetName(n string) { r.Name = n }

// SiteDeleteReq. DeleteFiles also moves a static site's folder to the
// recycle bin; certificates are always removed.
type SiteDeleteReq struct {
	Name        string `json:"name"`
	DeleteFiles bool   `json:"delete_files"`
}

func (r *SiteDeleteReq) SetName(n string) { r.Name = n }
func (r *SitePauseReq) SetName(n string)  { r.Name = n }

// SiteSSLReq. Mode "letsencrypt" starts a job (needs AgreeTOS: the
// administrator accepts Let's Encrypt's subscriber agreement; Email is
// optional); "custom" installs Cert (PEM chain) and Key (PEM); "none"
// removes the certificate (the site goes back to HTTP only).
type SiteSSLReq struct {
	Name     string `json:"name"`
	Mode     string `json:"mode"`
	Email    string `json:"email"`
	AgreeTOS bool   `json:"agree_tos"`
	Cert     string `json:"cert"`
	Key      string `json:"key"`
}

func (r *SiteSSLReq) SetName(n string) { r.Name = n }

// SiteSSLResp: Job is set for letsencrypt, Site otherwise.
type SiteSSLResp struct {
	Job  *Job  `json:"job"`
	Site *Site `json:"site"`
}

// ---- a website's own nginx configuration ----

const (
	MSitesNginx        = "Sites.Nginx"        // GET  /api/sites/{name}/nginx
	MSitesNginxSet     = "Sites.NginxSet"     // POST /api/sites/{name}/nginx (2FA re-check)
	MSitesNginxPreview = "Sites.NginxPreview" // POST /api/sites/{name}/nginx/preview
	MSitesNginxVersion = "Sites.NginxVersion" // GET  /api/sites/{name}/nginx/history/{id}
)

// SiteNginx is what the administrator wrote for a website. Mode "panel"
// (default): the panel writes the file from the website's settings and
// adds Server inside each server block that serves the site, Location
// inside its "location /". Mode "full": Full is the whole file, which the
// panel no longer rewrites (Server and Location are kept for going back).
type SiteNginx struct {
	Mode     string `json:"mode"`
	Server   string `json:"server"`
	Location string `json:"location"`
	Full     string `json:"full"`
}

type SiteNginxSetReq struct {
	Name string `json:"name"`
	SiteNginx
}

func (r *SiteNginxSetReq) SetName(n string) { r.Name = n }

// SiteNginxResp. Path: the site's file; File: what is in it now.
// Generated: the file the panel writes in mode "panel" (with the snippets).
// Warnings: what a full file breaks (certificate renewal, HTTPS, where
// requests go). History: the last saved versions, newest first.
type SiteNginxResp struct {
	SiteNginx
	Path      string             `json:"path"`
	File      string             `json:"file"`
	Generated string             `json:"generated"`
	Warnings  []string           `json:"warnings"`
	History   []SiteNginxVersion `json:"history"`
}

type SiteNginxVersion struct {
	ID   int64  `json:"id"`
	Time int64  `json:"time"`
	Mode string `json:"mode"`
}

type SiteNginxVersionReq struct {
	Name string `json:"name"`
	ID   int64  `json:"id"`
}

type SiteNginxPreviewResp struct {
	File string `json:"file"`
}

type SiteLogsReq struct {
	Name   string `json:"name"`
	Source string `json:"source"` // access (default), error; PHP websites: php (PHP errors), slow
	Lines  int    `json:"lines"`
	After  string `json:"after"`
}

// DomainCheck: where a name points, and whether that is this VPS.
type DomainCheck struct {
	Domain     string   `json:"domain"`
	Addresses  []string `json:"addresses"`
	PointsHere bool     `json:"points_here"`
	ServerIPs  []string `json:"server_ips"`
	Error      string   `json:"error"`
}

type DomainCheckReq struct {
	Domain string `json:"domain"`
}

// ---- swap ----

// SwapStatus: the swap of the VPS, and what the panel can create when it has
// none. SuggestMB is the size to suggest and Sizes what fits the disk; both
// are empty when TotalMB > 0 or Reason says why swap cannot be created. Job
// is the last creation, if any since the panel started.
type SwapStatus struct {
	TotalMB   int    `json:"total_mb"`
	MemMB     int    `json:"mem_mb"`
	FreeMB    int    `json:"free_mb"` // free disk space
	SuggestMB int    `json:"suggest_mb"`
	Sizes     []int  `json:"sizes"`
	Reason    string `json:"reason"`
	Job       *Job   `json:"job"`
}

type SwapCreateReq struct {
	SizeMB int `json:"size_mb"`
}

// ---- operating system updates and reboot ----

const (
	MSysUpdates      = "System.Updates"      // GET  /api/system/updates
	MSysUpdatesCheck = "System.UpdatesCheck" // POST /api/system/updates/check
	MSysUpgrade      = "System.Upgrade"      // POST /api/system/upgrade
	MSysUpgradeLog   = "System.UpgradeLog"   // GET  /api/system/upgrade/log?after=&lines=
	MSysReboot       = "System.Reboot"       // POST /api/system/reboot
	MSysRebootCancel = "System.RebootCancel" // POST /api/system/reboot/cancel
)

// PackageUpdate is one package an upgrade would install or change.
// Current is "" for a package that would be newly installed (a new
// kernel). Security: the new version comes from the security archive.
type PackageUpdate struct {
	Name      string `json:"name"`
	Current   string `json:"current"`
	Candidate string `json:"candidate"`
	Origin    string `json:"origin"`
	Security  bool   `json:"security"`
}

// UpgradeState is the last (or running) upgrade. Mode: "security" or
// "all". Upgraded counts the packages it installed or changed.
type UpgradeState struct {
	Running  bool   `json:"running"`
	Mode     string `json:"mode"`
	Started  int64  `json:"started"`
	Finished int64  `json:"finished"`
	OK       bool   `json:"ok"`
	Error    string `json:"error"`
	Upgraded int    `json:"upgraded"`
}

// SystemUpdates. ListsAt: when the package lists were last downloaded
// (apt-get update, by the panel or by Ubuntu's daily timer); the list of
// updates is only as fresh as that. Removals: packages a full upgrade would
// remove. RebootPackages: what asks for the reboot. KernelLatest: the newest
// installed kernel (differs from KernelRunning until a reboot).
// AutoSecurity: unattended-upgrades installs security updates by itself.
// RebootAt: a reboot is scheduled for then (0 = none).
type SystemUpdates struct {
	OS             string          `json:"os"`
	KernelRunning  string          `json:"kernel_running"`
	KernelLatest   string          `json:"kernel_latest"`
	UptimeSec      int64           `json:"uptime_sec"`
	ListsAt        int64           `json:"lists_at"`
	CheckedAt      int64           `json:"checked_at"`
	Packages       []PackageUpdate `json:"packages"`
	Total          int             `json:"total"`
	Security       int             `json:"security"`
	Removals       []string        `json:"removals"`
	RebootRequired bool            `json:"reboot_required"`
	RebootPackages []string        `json:"reboot_packages"`
	AutoSecurity   bool            `json:"auto_security"`
	Check          *Job            `json:"check"`
	Upgrade        UpgradeState    `json:"upgrade"`
	RebootAt       int64           `json:"reboot_at"`
}

// UpgradeReq: SecurityOnly installs only what comes from the security
// archive; otherwise everything (apt-get dist-upgrade), then removes
// packages nothing needs any more (old kernels).
type UpgradeReq struct {
	SecurityOnly bool `json:"security_only"`
}

type UpgradeLogReq struct {
	After string `json:"after"`
	Lines int    `json:"lines"`
}

// RebootReq. DelaySec 0-3600 (at least 5: the answer must get out first).
type RebootReq struct {
	DelaySec int `json:"delay_sec"`
}

// ---- Redis users per project ----

const (
	MRedisUsers      = "Redis.Users"      // GET  /api/redis/users
	MRedisUserSet    = "Redis.UserSet"    // POST /api/redis/users
	MRedisUserDelete = "Redis.UserDelete" // POST /api/redis/users/delete
)

// RedisUser is a project's own Redis user: it reads and writes only keys
// (and pub/sub channels) starting with Prefix, and cannot run FLUSHALL,
// KEYS, CONFIG, DEBUG, MONITOR or other administration commands. URL is
// the connection string with the password.
type RedisUser struct {
	Name     string `json:"name"`
	Prefix   string `json:"prefix"`
	Password string `json:"password"`
	URL      string `json:"url"`
	Created  int64  `json:"created"`
	// Project: a Go project of that name exists.
	Project bool `json:"project"`
}

type RedisUsersResp struct {
	Users []RedisUser `json:"users"`
}

// RedisUserSetReq creates the user Name (a project's name), or changes its
// Prefix (default "<name>:"); Rotate gives it a new password. SetEnv also
// puts REDIS_URL, REDIS_USERNAME, REDIS_PASSWORD and REDIS_KEY_PREFIX into
// the project's environment (and restarts it).
type RedisUserSetReq struct {
	Name   string `json:"name"`
	Prefix string `json:"prefix"`
	Rotate bool   `json:"rotate"`
	SetEnv bool   `json:"set_env"`
}

type RedisUserDeleteReq struct {
	Name string `json:"name"`
}

// ---- keys in Redis ----

const (
	MRedisKeys       = "Redis.Keys"       // POST /api/redis/keys
	MRedisValue      = "Redis.Value"      // POST /api/redis/value
	MRedisKeysDelete = "Redis.KeysDelete" // POST /api/redis/keys/delete (2FA re-check)
	MRedisTTL        = "Redis.TTL"        // POST /api/redis/keys/ttl (2FA re-check)
	MRedisOverview   = "Redis.Overview"   // GET  /api/redis/overview
	MRedisFlush      = "Redis.Flush"      // POST /api/redis/flush (2FA re-check)
	MSitesRedis      = "Sites.Redis"      // POST /api/sites/{name}/redis-prefix (2FA re-check)
)

// RedisScope is whose keys are meant: those of a project (its Redis
// user's), of a website (its prefix), or with neither, all.
type RedisScope struct {
	Project string `json:"project"`
	Site    string `json:"site"`
}

// RedisKeyRef names a key: ID is its name in URL-safe base64, as names need
// not be text.
type RedisKeyRef struct {
	DB int    `json:"db"`
	ID string `json:"id"`
}

// RedisKey: TTL in seconds (-1 = never expires).
type RedisKey struct {
	RedisKeyRef
	Name  string `json:"name"`
	Type  string `json:"type"`
	TTL   int64  `json:"ttl"`
	Bytes int64  `json:"bytes"`
}

// RedisKeysReq: Match is a pattern ("*", "?", "[ab]") that follows the
// scope's prefix.
type RedisKeysReq struct {
	RedisScope
	Match string `json:"match"`
}

// RedisKeysResp: Keys are the first of Total; Complete is false when time
// ran out before all were looked at.
type RedisKeysResp struct {
	Prefix   string     `json:"prefix"`
	Total    int64      `json:"total"`
	Complete bool       `json:"complete"`
	Keys     []RedisKey `json:"keys"`
}

type RedisValueReq struct {
	RedisScope
	RedisKeyRef
}

// RedisItem: Field is a hash's field, a sorted set's score or a stream
// entry's ID. Cut: Value is only the beginning.
type RedisItem struct {
	Field string `json:"field"`
	Value string `json:"value"`
	Cut   bool   `json:"cut"`
}

// RedisValue: Length counts the elements (bytes, for a string); Items are
// the first of them.
type RedisValue struct {
	RedisKey
	Length int64       `json:"length"`
	Items  []RedisItem `json:"items"`
}

// RedisKeysDeleteReq deletes Keys, or every key that matches Match.
type RedisKeysDeleteReq struct {
	RedisScope
	Keys  []RedisKeyRef `json:"keys"`
	Match string        `json:"match"`
}

type RedisKeysDeleteResp struct {
	Deleted  int64 `json:"deleted"`
	Complete bool  `json:"complete"`
}

// RedisTTLReq: the key expires in TTL seconds; 0 = never.
type RedisTTLReq struct {
	RedisScope
	RedisKeyRef
	TTL int64 `json:"ttl"`
}

// RedisGroup is the keys that begin alike, up to the first ":". Project or
// Site: whose they are, when known.
type RedisGroup struct {
	Prefix  string `json:"prefix"`
	Keys    int64  `json:"keys"`
	Bytes   int64  `json:"bytes"`
	Project string `json:"project"`
	Site    string `json:"site"`
}

// RedisOverview: Exact is false when sizes are estimated from a part of the
// keys. Hits and Misses since Redis started; Evicted: keys dropped for lack
// of memory.
type RedisOverview struct {
	Groups  []RedisGroup `json:"groups"`
	Keys    int64        `json:"keys"`
	Exact   bool         `json:"exact"`
	Hits    int64        `json:"hits"`
	Misses  int64        `json:"misses"`
	Evicted int64        `json:"evicted"`
	Expired int64        `json:"expired"`
	Clients int64        `json:"clients"`
	Uptime  int64        `json:"uptime"`
}

// SiteRedisReq: "" = the website has no keys of its own.
type SiteRedisReq struct {
	Name   string `json:"name"`
	Prefix string `json:"prefix"`
}

func (r *SiteRedisReq) SetName(n string) { r.Name = n }

// ---- phpMyAdmin ----

const (
	MPMA          = "PMA.Status"    // GET  /api/phpmyadmin
	MPMAInstall   = "PMA.Install"   // POST /api/phpmyadmin/install (also updates to the panel's release)
	MPMASettings  = "PMA.Settings"  // POST /api/phpmyadmin/settings
	MPMAUninstall = "PMA.Uninstall" // POST /api/phpmyadmin/uninstall (2FA re-check)
)

// PMAStatus is phpMyAdmin as the panel runs it. The browser opens
// https://<the panel's host>:Port + Path.
type PMAStatus struct {
	Installed bool     `json:"installed"`
	Version   string   `json:"version"` // installed release
	Latest    string   `json:"latest"`  // the release this panel installs
	PHP       string   `json:"php"`
	Port      int      `json:"port"`
	Path      string   `json:"path"` // "/<token>/"
	Allow     []string `json:"allow"`
	State     string   `json:"state"` // its php-fpm: active, failed, absent…
	// What it needs: nginx, MariaDB and a PHP version.
	Nginx       bool     `json:"nginx"`
	MariaDB     bool     `json:"mariadb"`
	PHPVersions []string `json:"php_versions"` // installed versions it runs on, newest first
	PHPMax      string   `json:"php_max"`      // newest version it supports officially
	DefaultPort int      `json:"default_port"`
	// Firewall: the panel opens Port on its firewall ("" when it has none).
	Firewall string `json:"firewall"`
	Job      *Job   `json:"job,omitempty"`
}

// PMAInstallReq installs phpMyAdmin (or, when it is there, brings it to the
// panel's release with the same settings: the fields are then ignored).
type PMAInstallReq struct {
	PHP   string   `json:"php"`
	Port  int      `json:"port"`
	Allow []string `json:"allow"`
}

// PMASettingsReq changes how it is served; NewPath draws a new secret path.
type PMASettingsReq struct {
	PHP     string   `json:"php"`
	Port    int      `json:"port"`
	Allow   []string `json:"allow"`
	NewPath bool     `json:"new_path"`
}

// Browser terminal: a root shell on a pseudo-terminal in the core, streamed
// to the browser over a websocket the web tier relays.
const (
	MTermOpen  = "Term.Open"  // GET  /api/terminal/ws (websocket; 2FA re-check when it is on)
	MTermList  = "Term.List"  // GET  /api/terminal/sessions
	MTermClose = "Term.Close" // POST /api/terminal/sessions/close
)

// TermSession is one open terminal.
type TermSession struct {
	ID         string `json:"id"`
	User       string `json:"user"`        // panel account that opened it
	IP         string `json:"ip"`          // address it was opened from
	Shell      string `json:"shell"`       // account the shell runs as
	Started    int64  `json:"started"`     // unix seconds
	LastActive int64  `json:"last_active"` // last input or output
	// Mine: opened from the panel session asking.
	Mine bool `json:"mine"`
}

// TermListResp lists the open terminals and the limits they live under.
type TermListResp struct {
	Sessions []TermSession `json:"sessions"`
	Max      int           `json:"max"`      // open at once
	IdleSec  int           `json:"idle_sec"` // closed after this long without input or output
	// Supported is false where the panel cannot start a terminal
	// (development on a platform without pseudo-terminals).
	Supported bool `json:"supported"`
}

// TermCloseReq closes one terminal.
type TermCloseReq struct {
	ID string `json:"id"`
}

// ---- customers' domains and the remote API ----

const (
	MSitesCustomList   = "Sites.CustomList"   // GET  /api/sites/{name}/custom-domains
	MSitesCustomAdd    = "Sites.CustomAdd"    // POST /api/sites/{name}/custom-domains
	MSitesCustomRemove = "Sites.CustomRemove" // POST /api/sites/{name}/custom-domains/remove
	MSitesCustomSSL    = "Sites.CustomSSL"    // POST /api/sites/{name}/custom-domains/ssl

	MAPITokensList   = "APITokens.List"   // GET  /api/api-tokens
	MAPITokensCreate = "APITokens.Create" // POST /api/api-tokens (2FA re-check)
	MAPITokensRevoke = "APITokens.Revoke" // POST /api/api-tokens/revoke (2FA re-check)

	// The remote API (/papi/v1), called with an API token.
	MPAPIDomainAdd    = "PAPI.DomainAdd"    // POST   /papi/v1/sites/{site}/domains
	MPAPIDomainGet    = "PAPI.DomainGet"    // GET    /papi/v1/sites/{site}/domains/{domain}
	MPAPIDomainRemove = "PAPI.DomainRemove" // DELETE /papi/v1/sites/{site}/domains/{domain}
	MPAPIDocs         = "PAPI.Docs"         // GET    /papi/v1/docs and /papi/v1/openapi.json (checks the token only)
)

// CustomDomain is a customer's name attached to a website (through the
// API or by hand), with its own certificate. SSL: "pending" (being
// issued, or waiting for a retry), "active" or "failed" (Error says why;
// the panel tries again every hour). ExpiresAt: the certificate's end.
type CustomDomain struct {
	Domain    string `json:"domain"`
	Site      string `json:"site"`
	SSL       string `json:"ssl"`
	Error     string `json:"error"`
	ExpiresAt int64  `json:"expires_at"`
	RenewAt   int64  `json:"renew_at"`
	Issuer    string `json:"issuer"`
	Test      bool   `json:"test"`
	LastTry   int64  `json:"last_try"`
	CreatedAt int64  `json:"created_at"`
	AddedBy   string `json:"added_by"`
	Job       *Job   `json:"job"`
}

type CustomDomainsResp struct {
	Domains []CustomDomain `json:"domains"`
}

// CustomDomainReq names a site (from the URL) and one of its customers'
// domains.
type CustomDomainReq struct {
	Site   string `json:"site"`
	Domain string `json:"domain"`
}

func (r *CustomDomainReq) SetName(n string) { r.Site = n }

// CustomDomainResp. Created: the domain was new (the API answers 202).
type CustomDomainResp struct {
	CustomDomain
	Created bool `json:"created"`
}

// APIToken is a remote API key as listed (the key itself is shown once,
// at creation). Sites: the websites it may change (empty: all).
// AllowIPs: the addresses or CIDR ranges it may be used from (empty: any).
type APIToken struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	Prefix    string   `json:"prefix"`
	Sites     []string `json:"sites"`
	AllowIPs  []string `json:"allow_ips"`
	CreatedAt int64    `json:"created_at"`
	LastUsed  int64    `json:"last_used"`
	LastIP    string   `json:"last_ip"`
}

type APITokensResp struct {
	Tokens []APIToken `json:"tokens"`
}

type APITokenCreateReq struct {
	Name     string   `json:"name"`
	Sites    []string `json:"sites"`
	AllowIPs []string `json:"allow_ips"`
}

// APITokenCreateResp: Key is the bearer token, shown this once.
type APITokenCreateResp struct {
	Key   string   `json:"key"`
	Token APIToken `json:"token"`
}

type APITokenRevokeReq struct {
	ID int64 `json:"id"`
}

// ---- the AI assistant ----

const (
	MAI       = "AI.Get"    // GET  /api/ai
	MAISet    = "AI.Set"    // POST /api/ai (2FA re-check)
	MAIModels = "AI.Models" // POST /api/ai/models (2FA re-check): the same body, not saved
	MAIChats  = "AI.Chats"  // GET  /api/ai/chats
	MAIChat   = "AI.Chat"   // GET  /api/ai/chat?id=
	MAIAsk    = "AI.Ask"    // POST /api/ai/ask {chat, text}
	MAIStop   = "AI.Stop"   // POST /api/ai/stop
	MAIForget = "AI.Forget" // POST /api/ai/forget {id}
)

// AIConf is how the assistant is set up. Key never comes back; left empty it
// stays as it is, unless the provider or the address changed. Logs: it may
// read the logs. Limit: tokens a day; LimitUSD: USD a day (0 = none), for a
// provider that tells the price.
type AIConf struct {
	On       bool    `json:"on"`
	Provider string  `json:"provider"` // openai, openrouter, gemini, other
	Base     string  `json:"base"`     // other only
	Key      string  `json:"key,omitempty"`
	HasKey   bool    `json:"has_key"`
	Model    string  `json:"model"`
	Logs     bool    `json:"logs"`
	Limit    int64   `json:"limit"`
	LimitUSD float64 `json:"limit_usd"`
	Used     AIUsage `json:"used"` // today
}

// AIUsage. Cost is in USD; Priced: the provider told it.
type AIUsage struct {
	Questions int     `json:"questions"`
	In        int64   `json:"in"`
	Out       int64   `json:"out"`
	Cost      float64 `json:"cost"`
	Priced    bool    `json:"priced"`
}

type AIModelsResp struct {
	Models []string `json:"models"`
}

type AIChat struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Updated int64  `json:"updated"`
	Running bool   `json:"running"`
}

type AIChatsResp struct {
	Chats []AIChat `json:"chats"`
}

type AIChatReq struct {
	ID int64 `json:"id"`
}

type AIChatResp struct {
	AIChat
	Messages []AIMessage `json:"messages"`
	Used     AIUsage     `json:"used"` // today
}

type AIAskReq struct {
	Chat int64  `json:"chat"` // 0 = a new one
	Text string `json:"text"`
}

// AIMessage. Role: user, assistant. State: running, done, stopped, error.
type AIMessage struct {
	ID       int64       `json:"id"`
	Role     string      `json:"role"`
	Text     string      `json:"text"`
	Time     int64       `json:"time"`
	State    string      `json:"state"`
	Error    string      `json:"error"`
	Steps    []AIStep    `json:"steps"`
	Findings []AIFinding `json:"findings"`
	Model    string      `json:"model"`
	Sec      int         `json:"sec"`
	Used     AIUsage     `json:"used"`
}

// AIStep is something the assistant looked at.
type AIStep struct {
	Label string `json:"label"`
	OK    bool   `json:"ok"`
}

// AIFinding is a problem the assistant points at. The words are its own;
// Link and Chart are the panel's, with the panel's numbers. Level: crit,
// warn, info. Area: site, project, database, security, server.
type AIFinding struct {
	Level  string   `json:"level"`
	Area   string   `json:"area"`
	Name   string   `json:"name"`  // the website or project ("" = the VPS)
	Label  string   `json:"label"` // what it is called: a website's domain
	Title  string   `json:"title"`
	Detail string   `json:"detail"`
	Steps  []string `json:"steps"`
	Link   string   `json:"link"`
	Chart  *AIChart `json:"chart"`
}

// AIChart is bars (Rows) or one line over the last 24 hours (T, V).
type AIChart struct {
	Title string     `json:"title"`
	Unit  string     `json:"unit"`
	Rows  []AIRow    `json:"rows,omitempty"`
	T     []int64    `json:"t,omitempty"`
	V     []*float64 `json:"v,omitempty"`
}

type AIRow struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
}
