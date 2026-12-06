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
	MProjectsList     = "Projects.List"           // GET  /api/projects
	MProjectsGet      = "Projects.Get"            // GET  /api/projects/{name}
	MProjectsCreate   = "Projects.Create"         // POST /api/projects
	MProjectsUpdate   = "Projects.Update"         // POST /api/projects/{name}
	MProjectsDelete   = "Projects.Delete"         // POST /api/projects/{name}/delete
	MProjectsAction   = "Projects.Action"         // POST /api/projects/{name}/action
	MProjectsFixPerms = "Projects.FixPermissions" // POST /api/projects/{name}/fix-permissions
	MProjectsLogs     = "Projects.Logs"           // GET  /api/projects/{name}/logs?lines=&after=
)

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
	// ExecProblem explains why State is no_binary.
	ExecProblem string `json:"exec_problem"`
}

// Project is a Go application run by the panel as its own system user.
// Env is only filled by Projects.Get.
type Project struct {
	ProjectSettings
	User      string        `json:"user"`
	CreatedAt int64         `json:"created_at"`
	Status    ProjectStatus `json:"status"`
}

// ProjectDefaults are the values suggested for a new project on this VPS.
// Root is the only directory projects may live in.
type ProjectDefaults struct {
	MemoryMaxMB int    `json:"memory_max_mb"`
	CPUCores    int    `json:"cpu_cores"`
	NextPort    int    `json:"next_port"`
	Root        string `json:"root"`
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

type FileExtractResp struct {
	Files   int      `json:"files"`
	Skipped []string `json:"skipped"`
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
