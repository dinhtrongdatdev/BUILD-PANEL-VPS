package mariadb

import (
	"fmt"
	"strings"

	"vpanel/internal/tuner"
)

// ConfPath is the panel's drop-in. Files in mariadb.conf.d are read in name
// order, so 99- comes last and wins.
const ConfPath = "/etc/mysql/mariadb.conf.d/99-vpanel.cnf"

// FilesPriv is the only directory LOAD DATA / SELECT INTO OUTFILE may use.
const FilesPriv = "/var/lib/mysql-files"

// RenderConfig produces the drop-in: security settings first, then sizes
// derived from this VPS. Every value is an integer from the tuner.
func RenderConfig(t tuner.MariaDB) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	ps := "OFF"
	if t.PerformanceSchema {
		ps = "ON"
	}
	w("# Managed by VPanel. Change it in the panel; this file is rewritten.")
	w("[mysqld]")
	w("# --- security ---")
	w("# Only this machine can connect: TCP on loopback, plus the unix socket.")
	w("bind-address = 127.0.0.1")
	w("skip-name-resolve")
	w("local-infile = 0")
	w("secure-file-priv = %s", FilesPriv)
	w("")
	w("# --- character set ---")
	w("character-set-server = utf8mb4")
	w("collation-server = utf8mb4_unicode_ci")
	w("")
	w("# --- sized for this VPS (%d connections) ---", t.MaxConnections)
	w("innodb_buffer_pool_size = %dM", t.BufferPoolMB)
	w("innodb_log_file_size = %dM", t.LogFileMB)
	w("innodb_io_capacity = %d", t.IOCapacity)
	w("innodb_io_capacity_max = %d", t.IOCapacityMax)
	w("max_connections = %d", t.MaxConnections)
	w("tmp_table_size = %dM", t.TmpTableMB)
	w("max_heap_table_size = %dM", t.TmpTableMB)
	w("table_open_cache = %d", t.TableOpenCache)
	w("thread_cache_size = %d", t.ThreadCacheSize)
	w("performance_schema = %s", ps)
	w("max_allowed_packet = 64M")
	w("")
	w("# --- slow queries are logged for the panel ---")
	w("slow_query_log = 1")
	w("slow_query_log_file = /var/log/mysql/mariadb-slow.log")
	w("long_query_time = 2")
	return b.String()
}

// TuningOf extracts what the status page shows.
func TuningOf(t tuner.MariaDB) (pool, logf, conns, tmp int) {
	return t.BufferPoolMB, t.LogFileMB, t.MaxConnections, t.TmpTableMB
}
