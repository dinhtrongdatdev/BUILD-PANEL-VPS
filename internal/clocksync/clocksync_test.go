package clocksync

import (
	"encoding/binary"
	"testing"
	"time"
)

func TestDateOffset(t *testing.T) {
	sent := time.Date(2026, 12, 12, 10, 0, 0, 200e6, time.UTC)
	recv := sent.Add(400 * time.Millisecond) // midpoint .400
	// The server said 10:00:05, i.e. somewhere in 10:00:05.000-.999.
	date := time.Date(2026, 12, 12, 10, 0, 5, 0, time.UTC)
	if got, want := DateOffset(sent, recv, date), 5100*time.Millisecond; got != want {
		t.Fatalf("offset %v, want %v", got, want)
	}
}

func TestAgree(t *testing.T) {
	s := time.Second
	if m, err := Agree([]time.Duration{30 * s, 31 * s, -900 * s}); err != nil || m != 30*s {
		t.Fatalf("one liar among three: %v %v", m, err)
	}
	if _, err := Agree([]time.Duration{0, 60 * s}); err == nil {
		t.Fatal("two sites far apart must not be trusted")
	}
	if m, err := Agree([]time.Duration{s, 2 * s}); err != nil || m != 2*s {
		t.Fatalf("two close sites: %v %v", m, err)
	}
}

func TestNTPTime(t *testing.T) {
	b := make([]byte, 8)
	want := time.Date(2026, 12, 12, 0, 0, 0, 500e6, time.UTC)
	binary.BigEndian.PutUint32(b, uint32(want.Unix()-ntpEpoch))
	binary.BigEndian.PutUint32(b[4:], 1<<31)
	if got := ntpTime(b); !got.Equal(want) {
		t.Fatalf("ntpTime %v, want %v", got, want)
	}
}
