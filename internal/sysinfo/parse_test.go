package sysinfo

import "testing"

func TestParseCPUStat(t *testing.T) {
	total, idle, ok := parseCPUStat("cpu  100 5 50 800 20 3 2 20 7 0\ncpu0 1 2 3 4 5 6 7 8 9 10\n")
	// guest (7) is excluded from the total; idle = idle + iowait.
	if !ok || total != 1000 || idle != 820 {
		t.Fatalf("total=%d idle=%d ok=%v", total, idle, ok)
	}
	if _, _, ok := parseCPUStat("intr 1 2 3\n"); ok {
		t.Fatal("missing cpu line accepted")
	}
}

func TestParseMeminfo(t *testing.T) {
	m := parseMeminfo("MemTotal:        2014388 kB\nMemAvailable:    1500000 kB\nHugePages_Total:       0\nSwapFree:              0 kB\n")
	if m["MemTotal"] != 2014388 || m["MemAvailable"] != 1500000 || m["HugePages_Total"] != 0 {
		t.Fatalf("%v", m)
	}
}

func TestParseNetDev(t *testing.T) {
	content := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 9999 10 0 0 0 0 0 0 9999 10 0 0 0 0 0 0
  eth0: 1000 10 0 0 0 0 0 0 2000 20 0 0 0 0 0 0
docker0: 5 1 0 0 0 0 0 0 5 1 0 0 0 0 0 0
veth12ab: 7 1 0 0 0 0 0 0 7 1 0 0 0 0 0 0
  ens3: 300 3 0 0 0 0 0 0 400 4 0 0 0 0 0 0
`
	rx, tx := parseNetDev(content)
	if rx != 1300 || tx != 2400 {
		t.Fatalf("rx=%d tx=%d", rx, tx)
	}
}

func TestParseDiskstats(t *testing.T) {
	content := ` 252       0 vda 100 0 2000 50 200 0 4000 80 0 100 130 0 0 0 0
 252       1 vda1 90 0 1900 40 190 0 3900 70 0 90 110 0 0 0 0
 259       0 nvme0n1 10 0 100 5 20 0 200 8 0 10 13 0 0 0 0
 259       1 nvme0n1p1 9 0 90 4 19 0 190 7 0 9 11 0 0 0 0
   7       0 loop0 5 0 50 1 0 0 0 0 0 1 1 0 0 0 0
`
	rd, wr := parseDiskstats(content)
	if rd != 2100*512 || wr != 4200*512 {
		t.Fatalf("rd=%d wr=%d", rd, wr)
	}
}

func TestParseCPUInfo(t *testing.T) {
	model, cores := parseCPUInfo("processor\t: 0\nmodel name\t: AMD EPYC 7B13\nprocessor\t: 1\nmodel name\t: AMD EPYC 7B13\n")
	if model != "AMD EPYC 7B13" || cores != 2 {
		t.Fatalf("%q %d", model, cores)
	}
}

func TestParseOSRelease(t *testing.T) {
	content := "PRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\nNAME=\"Ubuntu\"\nVERSION_ID=\"24.04\"\nID=ubuntu\nID_LIKE=debian\n"
	if got := parseOSRelease(content); got != "Ubuntu 24.04.1 LTS" {
		t.Fatalf("%q", got)
	}
	if id, v := parseOSVersion(content); id != "ubuntu" || v != "24.04" {
		t.Fatalf("%q %q", id, v)
	}
}

func TestParseMounts(t *testing.T) {
	content := `sysfs /sys sysfs rw 0 0
/dev/vda1 / ext4 rw,relatime 0 0
/dev/vda1 /var/lib/docker/overlay ext4 rw 0 0
/dev/vda15 /boot/efi vfat rw 0 0
/dev/loop3 /snap/core/1 ext4 ro 0 0
/dev/vdb /mnt/my\040data xfs rw 0 0
tmpfs /run tmpfs rw 0 0
`
	ms := parseMounts(content)
	if len(ms) != 2 || ms[0].point != "/" || ms[1].point != "/mnt/my data" || ms[1].fs != "xfs" {
		t.Fatalf("%+v", ms)
	}
}

func TestParsePidStat(t *testing.T) {
	// A command name containing spaces and a closing parenthesis.
	content := "1234 (my (odd) app) S 1 1234 1234 0 -1 4194560 500 0 0 0 30 12 0 0 20 0 5 0 100 123456789 2048 18446744073709551615 1 1 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0"
	comm, ticks, rss, ok := parsePidStat(content)
	if !ok || comm != "my (odd) app" || ticks != 42 || rss != 2048 {
		t.Fatalf("comm=%q ticks=%d rss=%d ok=%v", comm, ticks, rss, ok)
	}
	if _, _, _, ok := parsePidStat("garbage"); ok {
		t.Fatal("garbage accepted")
	}
}

func TestSamplerRatesAndRing(t *testing.T) {
	if r := rate(100, 300, 5); r != 0 {
		t.Fatalf("counter reset should yield 0, got %v", r)
	}
	if r := rate(1500, 500, 5); r != 200 {
		t.Fatalf("rate = %v", r)
	}
	s := NewSampler()
	for i := 0; i < historyLen+10; i++ {
		s.ring[s.head] = point{t: int64(i)}
		s.head = (s.head + 1) % historyLen
		if s.n < historyLen {
			s.n++
		}
	}
	h := s.History()
	if len(h.T) != historyLen || h.T[0] != 10 || h.T[historyLen-1] != historyLen+9 {
		t.Fatalf("ring order: len=%d first=%d last=%d", len(h.T), h.T[0], h.T[len(h.T)-1])
	}
}
