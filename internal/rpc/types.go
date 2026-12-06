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
