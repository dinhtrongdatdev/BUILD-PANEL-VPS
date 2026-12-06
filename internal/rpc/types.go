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
	MAuthPassword      = "Auth.ChangePassword"     // POST /api/auth/password
	MAuthRecoveryRegen = "Auth.RecoveryRegenerate" // POST /api/auth/recovery/regenerate
	MAuthSessions      = "Auth.Sessions"           // GET  /api/auth/sessions
	MAuthSessionRevoke = "Auth.SessionRevoke"      // POST /api/auth/sessions/revoke

	MSystemOverview = "System.Overview" // GET /api/system/overview
	MSystemHistory  = "System.History"  // GET /api/system/history
	MSystemTuning   = "System.Tuning"   // GET /api/system/tuning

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
}

type ElevateResp struct {
	ElevatedUntil int64 `json:"elevated_until"`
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
	MProjectsList     = "Projects.List"     // GET  /api/projects
	MProjectsGet      = "Projects.Get"      // GET  /api/projects/{name}
	MProjectsCreate   = "Projects.Create"   // POST /api/projects
	MProjectsUpdate   = "Projects.Update"   // POST /api/projects/{name}
	MProjectsDelete   = "Projects.Delete"   // POST /api/projects/{name}/delete
	MProjectsAction   = "Projects.Action"   // POST /api/projects/{name}/action
	MProjectsRollback = "Projects.Rollback" // POST /api/projects/{name}/rollback
	MProjectsLogs     = "Projects.Logs"     // GET  /api/projects/{name}/logs?lines=&after=
	MProjectsUpload   = "Projects.Upload"   // PUT  /api/projects/{name}/binary  (raw file body)
)

// EnvVar is one environment variable of a project.
type EnvVar struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ProjectSettings is what an administrator chooses for a project. It is the
// body of create and update (name comes from the URL on update).
//
// Sandbox is "strict" (default), "standard" or "compat". MemoryMaxMB and
// CPUQuotaPct of 0 mean "no limit". AllowJIT lifts the write-xor-execute
// memory rule for binaries that embed a JIT.
//
// A project is deployed by uploading either a single Linux binary or an
// archive (.zip / .tar.gz) holding the binary together with the directories
// it needs (static files, templates...). Exec names the executable inside
// an archive as a path relative to its root ("server", "bin/api"); empty
// means "find it" (the only Linux executable at the top level). Writable
// lists top-level directories the application writes to ("upload"): those
// are real directories that persist across deployments. Everything else in
// an archive is read-only and switches with each release.
type ProjectSettings struct {
	Name        string   `json:"name"`
	Port        int      `json:"port"`
	Args        []string `json:"args"`
	Env         []EnvVar `json:"env"`
	Sandbox     string   `json:"sandbox"`
	MemoryMaxMB int      `json:"memory_max_mb"`
	CPUQuotaPct int      `json:"cpu_quota_pct"`
	AllowJIT    bool     `json:"allow_jit"`
	Exec        string   `json:"exec"`
	Writable    []string `json:"writable"`
}

// SetName lets the web tier fill the name from the URL path.
func (p *ProjectSettings) SetName(n string) { p.Name = n }

// ProjectStatus is the live state of a project's service.
// State: running, starting, stopped, failed, or no_binary (nothing uploaded yet).
type ProjectStatus struct {
	State     string  `json:"state"`
	PID       int     `json:"pid"`
	Since     int64   `json:"since"`
	Restarts  int     `json:"restarts"`
	MemoryMB  float64 `json:"memory_mb"`
	CPUSec    float64 `json:"cpu_sec"`
	LastExit  string  `json:"last_exit"`
	Listening bool    `json:"listening"`
}

// Release is one upload: a binary, or an unpacked archive. ID sorts by
// upload time. Size and SHA256 are those of the uploaded file; Exec is the
// executable inside the release and Files the number of files it contains
// (1 for a bare binary).
type Release struct {
	ID      string `json:"id"`
	Time    int64  `json:"time"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	Current bool   `json:"current"`
	Exec    string `json:"exec"`
	Files   int    `json:"files"`
}

// Project is a Go application run by the panel as its own system user.
// Env and Releases are only filled by Projects.Get.
type Project struct {
	ProjectSettings
	User      string        `json:"user"`
	Dir       string        `json:"dir"`
	CreatedAt int64         `json:"created_at"`
	Status    ProjectStatus `json:"status"`
	Releases  []Release     `json:"releases"`
}

// ProjectDefaults are the values suggested for a new project on this VPS.
type ProjectDefaults struct {
	MemoryMaxMB int `json:"memory_max_mb"`
	CPUCores    int `json:"cpu_cores"`
	NextPort    int `json:"next_port"`
}

type ProjectListResp struct {
	Projects []Project       `json:"projects"`
	Defaults ProjectDefaults `json:"defaults"`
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

type ProjectRollbackReq struct {
	Name    string `json:"name"`
	Release string `json:"release"`
}

func (p *ProjectRollbackReq) SetName(n string) { p.Name = n }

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

// ProjectUploadResp.Notes are things the administrator should know about
// the deployment (for example an archive entry that was skipped because the
// application already owns a file of that name).
type ProjectUploadResp struct {
	Release Release       `json:"release"`
	Status  ProjectStatus `json:"status"`
	Notes   []string      `json:"notes"`
}
