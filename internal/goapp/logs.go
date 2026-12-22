package goapp

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"

	"vpanel/internal/rpc"
)

// reCursor is what a journal cursor looks like. The value comes back from
// the browser and goes onto a journalctl command line, so it is checked.
var reCursor = regexp.MustCompile(`^[A-Za-z0-9=;:_-]{1,512}$`)

// ValidCursor reports whether s may be passed to journalctl --after-cursor.
func ValidCursor(s string) bool { return reCursor.MatchString(s) }

const maxMessage = 8192

// journalText decodes a journal field, which is a string, or an array of
// byte values when the content is not valid UTF-8.
func journalText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var bytes []byte
	var nums []int
	if json.Unmarshal(raw, &nums) == nil {
		for _, n := range nums {
			bytes = append(bytes, byte(n))
		}
		return strings.ToValidUTF8(string(bytes), "�")
	}
	return ""
}

// ParseJournal turns `journalctl -o json` output (one JSON object per line)
// into log entries and returns the cursor of the last line.
func ParseJournal(out string) (entries []rpc.LogEntry, cursor string) {
	entries = []rpc.LogEntry{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			continue
		}
		var f map[string]json.RawMessage
		if json.Unmarshal([]byte(line), &f) != nil {
			continue
		}
		e := rpc.LogEntry{Priority: 6}
		if us, err := strconv.ParseInt(journalText(f["__REALTIME_TIMESTAMP"]), 10, 64); err == nil {
			e.Time = us / 1000
		}
		if p, err := strconv.Atoi(journalText(f["PRIORITY"])); err == nil && p >= 0 && p <= 7 {
			e.Priority = p
		}
		e.PID, _ = strconv.Atoi(journalText(f["_PID"]))
		// Lines about the unit written by systemd itself (started, exited,
		// restart scheduled) come from PID 1, not from the application.
		e.System = e.PID == 1 || journalText(f["SYSLOG_IDENTIFIER"]) == "systemd"
		e.Message = journalText(f["MESSAGE"])
		if len(e.Message) > maxMessage {
			e.Message = e.Message[:maxMessage] + "…"
		}
		if c := journalText(f["__CURSOR"]); c != "" {
			cursor = c
		}
		entries = append(entries, e)
	}
	return entries, cursor
}

// ParseShow reads `systemctl show` output (Key=Value lines) into a map.
func ParseShow(out string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			m[k] = v
		}
	}
	return m
}

// ParseShowUnits reads `systemctl show` output for several units (blocks
// separated by an empty line, each with its Id) into a map by unit.
func ParseShowUnits(out string) map[string]map[string]string {
	units := map[string]map[string]string{}
	for _, block := range strings.Split(out, "\n\n") {
		if m := ParseShow(block); m["Id"] != "" {
			units[m["Id"]] = m
		}
	}
	return units
}

// statusFromShow builds the status from systemd's view of the unit.
// hasBinary says whether anything has been uploaded yet.
func statusFromShow(m map[string]string, hasBinary bool) rpc.ProjectStatus {
	st := rpc.ProjectStatus{}
	switch m["ActiveState"] {
	case "active", "reloading":
		st.State = "running"
	case "activating":
		st.State = "starting"
	case "failed":
		st.State = "failed"
	default:
		st.State = "stopped"
	}
	// Between automatic restarts the unit is "activating (auto-restart)".
	if m["SubState"] == "auto-restart" {
		st.State = "starting"
	}
	if !hasBinary {
		st.State = "no_binary"
	}
	st.PID, _ = strconv.Atoi(m["MainPID"])
	st.Restarts, _ = strconv.Atoi(m["NRestarts"])
	if st.State == "running" {
		// With --timestamp=unix the value is "@<seconds>".
		st.Since, _ = strconv.ParseInt(strings.TrimPrefix(m["ActiveEnterTimestamp"], "@"), 10, 64)
		if n, err := strconv.ParseUint(m["MemoryCurrent"], 10, 64); err == nil && n < 1<<60 {
			st.MemoryMB = math.Round(float64(n)/(1<<20)*10) / 10
		}
	}
	if n, err := strconv.ParseUint(m["CPUUsageNSec"], 10, 64); err == nil && n < 1<<62 {
		st.CPUSec = math.Round(float64(n)/1e9*100) / 100
	}
	// How the main process last ended, if it did.
	code, status := m["ExecMainCode"], m["ExecMainStatus"]
	switch code {
	case "1": // CLD_EXITED
		if status != "" && status != "0" {
			st.LastExit = "thoát với mã " + status
		}
	case "2", "3": // CLD_KILLED, CLD_DUMPED
		st.LastExit = "bị dừng bởi tín hiệu " + signalName(status)
	}
	if m["Result"] == "oom-kill" {
		st.LastExit = "bị kernel dừng vì hết bộ nhớ (OOM)"
	}
	return st
}

// ExitText describes how a main process ended, from systemd's ExecMainCode
// and ExecMainStatus; "" for a clean exit.
func ExitText(code, status string) string {
	switch code {
	case "1": // CLD_EXITED
		if status != "" && status != "0" {
			return "thoát với mã " + status
		}
	case "2", "3": // CLD_KILLED, CLD_DUMPED
		return "bị dừng bởi tín hiệu " + signalName(status)
	}
	return ""
}

func signalName(n string) string {
	switch n {
	case "9":
		return "KILL"
	case "15":
		return "TERM"
	case "11":
		return "SEGV"
	case "6":
		return "ABRT"
	case "2":
		return "INT"
	}
	return n
}

// ParseJournalSystem is ParseJournal for the whole journal: each line also
// says which unit and program wrote it.
func ParseJournalSystem(out string) (entries []rpc.SystemLogEntry, cursor string) {
	entries = []rpc.SystemLogEntry{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			continue
		}
		var f map[string]json.RawMessage
		if json.Unmarshal([]byte(line), &f) != nil {
			continue
		}
		e := rpc.SystemLogEntry{Priority: 6}
		if us, err := strconv.ParseInt(journalText(f["__REALTIME_TIMESTAMP"]), 10, 64); err == nil {
			e.Time = us / 1000
		}
		if p, err := strconv.Atoi(journalText(f["PRIORITY"])); err == nil && p >= 0 && p <= 7 {
			e.Priority = p
		}
		e.PID, _ = strconv.Atoi(journalText(f["_PID"]))
		e.Unit = journalText(f["_SYSTEMD_UNIT"])
		if e.Unit == "" {
			e.Unit = journalText(f["UNIT"]) // lines systemd writes about a unit
		}
		e.Ident = journalText(f["SYSLOG_IDENTIFIER"])
		if e.Ident == "" {
			e.Ident = journalText(f["_COMM"])
		}
		e.Message = journalText(f["MESSAGE"])
		if len(e.Message) > maxMessage {
			e.Message = e.Message[:maxMessage] + "…"
		}
		if c := journalText(f["__CURSOR"]); c != "" {
			cursor = c
		}
		entries = append(entries, e)
	}
	return entries, cursor
}
