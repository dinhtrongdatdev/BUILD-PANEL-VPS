package redisd

import (
	"strings"
	"testing"
)

func TestRenderAndValidate(t *testing.T) {
	s := Settings{PasswordEnabled: true, Password: strings.Repeat("aB3", 11), MaxMemoryMB: 256, Policy: "allkeys-lru"}
	if err := s.Validate(8000); err != nil {
		t.Fatal(err)
	}
	c := Render(s)
	for _, want := range []string{"bind 127.0.0.1 -::1", "protected-mode yes", "maxmemory 256mb", "maxmemory-policy allkeys-lru", "requirepass " + s.Password} {
		if !strings.Contains(c, want) {
			t.Errorf("config is missing %q", want)
		}
	}
	off := s
	off.PasswordEnabled = false
	if strings.Contains(Render(off), "requirepass") {
		t.Error("password rendered although disabled")
	}
	for name, bad := range map[string]Settings{
		"short password":      {PasswordEnabled: true, Password: "abc", MaxMemoryMB: 256, Policy: "allkeys-lru"},
		"newline in password": {PasswordEnabled: true, Password: strings.Repeat("a", 20) + "\nslaveof x", MaxMemoryMB: 256, Policy: "allkeys-lru"},
		"tiny memory":         {MaxMemoryMB: 4, Policy: "allkeys-lru"},
		"most of the RAM":     {MaxMemoryMB: 7000, Policy: "allkeys-lru"},
		"unknown policy":      {MaxMemoryMB: 256, Policy: "random"},
	} {
		if bad.Validate(8000) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if DefaultMaxMemory(957) != 95 || DefaultMaxMemory(400) != 64 || DefaultMaxMemory(64000) != 1024 {
		t.Error("default memory")
	}
}

func TestParseInfo(t *testing.T) {
	info := ParseInfo("# Server\r\nredis_version:7.2.4\r\nused_memory:1048576\r\n# Keyspace\r\ndb0:keys=3,expires=0,avg_ttl=0\r\ndb2:keys=4,expires=1,avg_ttl=0\r\n")
	if info["redis_version"] != "7.2.4" || info["used_memory"] != "1048576" || info["keys"] != "7" {
		t.Fatalf("%v", info)
	}
}
