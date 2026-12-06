// Package sysinfo reads host and resource statistics straight from /proc and
// /sys. The types in this file are part of the HTTP API contract.
package sysinfo

// Host is static information about the machine.
type Host struct {
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	Kernel   string `json:"kernel"`
	Arch     string `json:"arch"`
	CPUModel string `json:"cpu_model"`
	Cores    int    `json:"cores"`
	BootTime int64  `json:"boot_time"`
}

// CPU usage is a percentage over the last sampling interval (0-100, all cores).
type CPU struct {
	UsagePct float64 `json:"usage_pct"`
	Load1    float64 `json:"load1"`
	Load5    float64 `json:"load5"`
	Load15   float64 `json:"load15"`
}

type Mem struct {
	TotalMB     int64   `json:"total_mb"`
	UsedMB      int64   `json:"used_mb"`
	AvailableMB int64   `json:"available_mb"`
	CachedMB    int64   `json:"cached_mb"`
	UsedPct     float64 `json:"used_pct"`
	SwapTotalMB int64   `json:"swap_total_mb"`
	SwapUsedMB  int64   `json:"swap_used_mb"`
}

type Disk struct {
	Mount         string  `json:"mount"`
	Device        string  `json:"device"`
	FS            string  `json:"fs"`
	TotalGB       float64 `json:"total_gb"`
	UsedGB        float64 `json:"used_gb"`
	FreeGB        float64 `json:"free_gb"`
	UsedPct       float64 `json:"used_pct"`
	InodesUsedPct float64 `json:"inodes_used_pct"`
}

// Net rates are bytes per second summed over all non-loopback interfaces.
type Net struct {
	RxBps   float64 `json:"rx_bps"`
	TxBps   float64 `json:"tx_bps"`
	RxBytes uint64  `json:"rx_bytes"`
	TxBytes uint64  `json:"tx_bytes"`
}

// DiskIO rates are bytes per second summed over all whole disks.
type DiskIO struct {
	ReadBps  float64 `json:"read_bps"`
	WriteBps float64 `json:"write_bps"`
}

type Proc struct {
	PID    int     `json:"pid"`
	Name   string  `json:"name"`
	User   string  `json:"user"`
	CPUPct float64 `json:"cpu_pct"`
	RSSMB  float64 `json:"rss_mb"`
}

// Service State is one of: active, inactive, failed, absent.
type Service struct {
	Name  string `json:"name"`
	Unit  string `json:"unit"`
	State string `json:"state"`
}

// Overview is the payload of GET /api/system/overview.
type Overview struct {
	Time      int64     `json:"time"`
	UptimeSec int64     `json:"uptime_sec"`
	Host      Host      `json:"host"`
	CPU       CPU       `json:"cpu"`
	Mem       Mem       `json:"mem"`
	Disks     []Disk    `json:"disks"`
	Net       Net       `json:"net"`
	DiskIO    DiskIO    `json:"disk_io"`
	Procs     []Proc    `json:"procs"`
	Services  []Service `json:"services"`
}

// History is columnar (one slice per series, same length as T) so it can be
// handed straight to a charting library. Payload of GET /api/system/history.
type History struct {
	StepSec   int       `json:"step_sec"`
	T         []int64   `json:"t"`
	CPU       []float64 `json:"cpu"`
	Mem       []float64 `json:"mem"`
	Load      []float64 `json:"load"`
	Rx        []float64 `json:"rx"`
	Tx        []float64 `json:"tx"`
	DiskRead  []float64 `json:"disk_read"`
	DiskWrite []float64 `json:"disk_write"`
}
