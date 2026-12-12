// Package tuner derives service settings from the hardware of the VPS.
// The types in this file are part of the HTTP API contract.
package tuner

// Hardware is what the tuner looks at.
type Hardware struct {
	Cores       int  `json:"cores"`
	MemTotalMB  int  `json:"mem_total_mb"`
	SwapTotalMB int  `json:"swap_total_mb"`
	DiskTotalGB int  `json:"disk_total_gb"`
	DiskFreeGB  int  `json:"disk_free_gb"`
	Rotational  bool `json:"rotational"`
}

// Profile decides how RAM is split between the database and the Go apps.
type Profile string

const (
	ProfileBalanced Profile = "balanced"
	ProfileDB       Profile = "db"
	ProfileApp      Profile = "app"
)

type MariaDB struct {
	BufferPoolMB      int  `json:"buffer_pool_mb"`
	LogFileMB         int  `json:"log_file_mb"`
	MaxConnections    int  `json:"max_connections"`
	TmpTableMB        int  `json:"tmp_table_mb"`
	TableOpenCache    int  `json:"table_open_cache"`
	ThreadCacheSize   int  `json:"thread_cache_size"`
	IOCapacity        int  `json:"io_capacity"`
	IOCapacityMax     int  `json:"io_capacity_max"`
	PerformanceSchema bool `json:"performance_schema"`
}

type Nginx struct {
	WorkerProcesses   int `json:"worker_processes"`
	WorkerConnections int `json:"worker_connections"`
	RlimitNofile      int `json:"rlimit_nofile"`
	SSLSessionCacheMB int `json:"ssl_session_cache_mb"`
}

// PHPFPM: MaxChildren/IdleTimeoutSec are the old phpMyAdmin pool's; the
// Site* values are the defaults of each PHP website's own php-fpm.
type PHPFPM struct {
	MaxChildren    int `json:"max_children"`
	IdleTimeoutSec int `json:"idle_timeout_sec"`
	// SiteMaxChildren: worker processes per website.
	SiteMaxChildren int `json:"site_max_children"`
	// SiteMemoryLimitMB: PHP's memory_limit per request.
	SiteMemoryLimitMB int `json:"site_memory_limit_mb"`
	// OpcacheMB: OPcache memory of each website.
	OpcacheMB int `json:"opcache_mb"`
	// PM: "ondemand" (workers start with traffic and stop when idle: no RAM
	// spent on quiet websites) or "dynamic" (a few kept warm).
	PM string `json:"pm"`
}

// GoApp holds the defaults suggested for a new Go project.
type GoApp struct {
	MemoryHighMB int `json:"memory_high_mb"`
	MemoryMaxMB  int `json:"memory_max_mb"`
	GoMemLimitMB int `json:"gomemlimit_mb"`
	CPUQuotaPct  int `json:"cpu_quota_pct"`
	LimitNofile  int `json:"limit_nofile"`
}

type Panel struct {
	Argon2MemoryKiB uint32 `json:"argon2_memory_kib"`
	Argon2Time      uint32 `json:"argon2_time"`
	Argon2Threads   uint8  `json:"argon2_threads"`
	CoreMemLimitMB  int    `json:"core_mem_limit_mb"`
	WebMemLimitMB   int    `json:"web_mem_limit_mb"`
}

type Kernel struct {
	Somaxconn  int  `json:"somaxconn"`
	FileMax    int  `json:"file_max"`
	Swappiness int  `json:"swappiness"`
	SwapfileMB int  `json:"swapfile_mb"`
	BBR        bool `json:"bbr"`
}

type Journald struct {
	SystemMaxUseMB int `json:"system_max_use_mb"`
}

// Plan is the full set of derived settings.
type Plan struct {
	Profile  Profile  `json:"profile"`
	MariaDB  MariaDB  `json:"mariadb"`
	Nginx    Nginx    `json:"nginx"`
	PHPFPM   PHPFPM   `json:"php_fpm"`
	GoApp    GoApp    `json:"go_app"`
	Panel    Panel    `json:"panel"`
	Kernel   Kernel   `json:"kernel"`
	Journald Journald `json:"journald"`
}
