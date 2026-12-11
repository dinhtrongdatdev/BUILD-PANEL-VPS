package rpc

// ---- backups made by backup tasks, and where they are copied to ----

const (
	MBackupsList     = "Backups.List"     // GET  /api/backups
	MBackupsDelete   = "Backups.Delete"   // POST /api/backups/{id}/delete
	MBackupsRestore  = "Backups.Restore"  // POST /api/backups/{id}/restore
	MBackupsDownload = "Backups.Download" // GET  /api/backups/{id}/download

	MBackupTargets      = "BackupTargets.List"   // GET  /api/backup-targets
	MBackupTargetSet    = "BackupTargets.Set"    // POST /api/backup-targets
	MBackupTargetDelete = "BackupTargets.Delete" // POST /api/backup-targets/{id}/delete
	MBackupTargetTest   = "BackupTargets.Test"   // POST /api/backup-targets/{id}/test
)

// Kinds of storage.
const (
	TargetS3   = "s3"
	TargetSFTP = "sftp"
)

// Backup is one backup file. Local: a copy is on this VPS; Targets: the
// storages holding a copy.
type Backup struct {
	ID       int64   `json:"id"`
	TaskID   int64   `json:"task_id"`
	TaskName string  `json:"task_name"`
	Kind     string  `json:"kind"` // files or mariadb
	Database string  `json:"database"`
	Name     string  `json:"name"`
	Size     int64   `json:"size"`
	SHA256   string  `json:"sha256"`
	Created  int64   `json:"created"`
	Local    bool    `json:"local"`
	Targets  []int64 `json:"targets"`
}

type BackupsResp struct {
	Backups []Backup       `json:"backups"`
	Targets []BackupTarget `json:"targets"`
	// FreeBytes is the free space where local backups are kept (-1: unknown).
	FreeBytes int64 `json:"free_bytes"`
}

type BackupIDReq struct {
	ID int64 `json:"id"`
}

func (r *BackupIDReq) SetName(n string) { r.ID = parseID(n) }

// BackupRestoreReq: a files backup is unpacked into Dest (a folder of
// /www/wwwroot; existing files are replaced only with Overwrite); a
// MariaDB backup is loaded into Database (default: the one it came from).
// From picks the copy: 0 = this VPS if it has one, else the first storage.
type BackupRestoreReq struct {
	ID        int64  `json:"id"`
	Dest      string `json:"dest"`
	Overwrite bool   `json:"overwrite"`
	Database  string `json:"database"`
	From      int64  `json:"from"`
}

func (r *BackupRestoreReq) SetName(n string) { r.ID = parseID(n) }

// BackupTarget is a storage backups are copied to. Secrets (SecretKey,
// Password and the SFTP private key) are written, never read back:
// HasSecret says one is stored, and an empty field on Set keeps it.
type BackupTarget struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// S3
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix"`
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key,omitempty"`
	PathStyle bool   `json:"path_style"`
	// SFTP. Auth is password or key; with key the panel makes the key pair
	// and PublicKey is the line to add to the server's authorized_keys.
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Dir      string `json:"dir"`
	Auth     string `json:"auth"`
	Password string `json:"password,omitempty"`
	// read only
	PublicKey       string `json:"public_key"`
	HostFingerprint string `json:"host_fingerprint"`
	HasSecret       bool   `json:"has_secret"`
	Created         int64  `json:"created"`
	// ResetHostKey (Set only) forgets the pinned SFTP host key, to accept
	// the new one of a reinstalled server at the next test.
	ResetHostKey bool `json:"reset_host_key,omitempty"`
}

func (r *BackupTarget) SetName(n string) { r.ID = parseID(n) }

type BackupTargetsResp struct {
	Targets []BackupTarget `json:"targets"`
}

// BackupTargetTestResp: Pinned is set when this test accepted the SFTP
// server's key (the first test): the administrator should check
// HostFingerprint against the server.
type BackupTargetTestResp struct {
	OK              bool   `json:"ok"`
	Error           string `json:"error"`
	HostFingerprint string `json:"host_fingerprint"`
	Pinned          bool   `json:"pinned"`
}
