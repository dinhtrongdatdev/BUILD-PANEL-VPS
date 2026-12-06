package auth

import (
	"strings"
	"testing"
	"time"
)

var testParams = Params{MemoryKiB: 8 * 1024, Time: 1, Threads: 1}

func TestPasswordRoundTrip(t *testing.T) {
	h, err := Hash("correct horse battery", testParams)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=8192,t=1,p=1$") {
		t.Fatalf("unexpected format: %s", h)
	}
	if ok, err := Verify("correct horse battery", h); err != nil || !ok {
		t.Fatalf("verify good: %v %v", ok, err)
	}
	if ok, _ := Verify("correct horse batterz", h); ok {
		t.Fatal("wrong password accepted")
	}
	h2, _ := Hash("correct horse battery", testParams)
	if h == h2 {
		t.Fatal("salt not random")
	}
}

func TestVerifyRejectsMalformed(t *testing.T) {
	for _, s := range []string{
		"", "plain", "$argon2i$v=19$m=8192,t=1,p=1$c2FsdHNhbHQ$aGFzaA",
		"$argon2id$v=19$m=999999999,t=1,p=1$c2FsdHNhbHQ$aGFzaA",
		"$argon2id$v=19$m=8192,t=99,p=1$c2FsdHNhbHQ$aGFzaA",
		"$argon2id$v=18$m=8192,t=1,p=1$c2FsdHNhbHQ$aGFzaA",
	} {
		if ok, err := Verify("x", s); ok || err == nil {
			t.Errorf("Verify accepted malformed hash %q", s)
		}
	}
}

func TestPolicy(t *testing.T) {
	if CheckPolicy("short") == nil || CheckPolicy("aaaaaaaaaaaaaaaa") == nil {
		t.Error("weak password accepted")
	}
	if CheckPolicy(strings.Repeat("ab12", 40)) == nil {
		t.Error("over-long password accepted")
	}
	if err := CheckPolicy("Tr0ub4dor&3xyz"); err != nil {
		t.Errorf("good password rejected: %v", err)
	}
}

// RFC 6238 appendix B test vectors (SHA-1, secret "12345678901234567890"),
// truncated to 6 digits.
func TestTOTPVectors(t *testing.T) {
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	cases := map[int64]string{
		59:          "287082",
		1111111109:  "081804",
		1111111111:  "050471",
		1234567890:  "005924",
		2000000000:  "279037",
		20000000000: "353130",
	}
	for ts, want := range cases {
		got, err := TOTPNow(secret, time.Unix(ts, 0))
		if err != nil || got != want {
			t.Errorf("t=%d got %s want %s (%v)", ts, got, want, err)
		}
	}
}

func TestTOTPVerifyWindowAndReplay(t *testing.T) {
	secret, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	code, _ := TOTPNow(secret, now)

	step, ok := VerifyTOTP(secret, code, now, 0)
	if !ok || step != now.Unix()/30 {
		t.Fatalf("current code rejected")
	}
	if _, ok := VerifyTOTP(secret, code, now, step); ok {
		t.Fatal("replayed code accepted")
	}
	if _, ok := VerifyTOTP(secret, code, now.Add(30*time.Second), 0); !ok {
		t.Fatal("code from previous step rejected")
	}
	if _, ok := VerifyTOTP(secret, code, now.Add(90*time.Second), 0); ok {
		t.Fatal("stale code accepted")
	}
	for _, bad := range []string{"", "12345", "1234567", "abcdef", "12 456"} {
		if _, ok := VerifyTOTP(secret, bad, now, 0); ok {
			t.Errorf("malformed code %q accepted", bad)
		}
	}
}

func TestOTPAuthURL(t *testing.T) {
	u := OTPAuthURL("VPanel", "admin@host", "ABC")
	if !strings.HasPrefix(u, "otpauth://totp/VPanel:admin@host?") || !strings.Contains(u, "secret=ABC") || !strings.Contains(u, "issuer=VPanel") {
		t.Errorf("unexpected url %s", u)
	}
}

func TestTokensAndRecovery(t *testing.T) {
	tok, hash, err := NewToken()
	if err != nil || len(tok) < 40 || HashToken(tok) != hash || tok == hash {
		t.Fatalf("token: %q %q %v", tok, hash, err)
	}
	plain, hashes, err := NewRecoveryCodes(10)
	if err != nil || len(plain) != 10 || len(hashes) != 10 {
		t.Fatal(err)
	}
	if i := MatchRecovery(strings.ToUpper(plain[3]), hashes); i != 3 {
		t.Errorf("recovery match = %d", i)
	}
	if i := MatchRecovery(strings.ReplaceAll(plain[7], "-", " "), hashes); i != 7 {
		t.Errorf("recovery match without dashes = %d", i)
	}
	if MatchRecovery("aaaa-bbbb-cccc", hashes) != -1 || MatchRecovery("", hashes) != -1 {
		t.Error("bogus recovery code matched")
	}
	pw, _ := RandomPassword(20)
	if len(pw) != 20 || strings.ContainsAny(pw, "0O1lI") {
		t.Errorf("password alphabet: %s", pw)
	}
}

func TestPasswordChecksAreBoundedNotQueuedForever(t *testing.T) {
	h, err := Hash("correct horse battery", testParams)
	if err != nil {
		t.Fatal(err)
	}
	// Fill every waiting slot, as a burst of concurrent logins would.
	for i := 0; i < maxQueued; i++ {
		hashQueue <- struct{}{}
	}
	if ok, err := Verify("correct horse battery", h); ok || err != ErrBusy {
		t.Fatalf("full queue: ok=%v err=%v, want ErrBusy", ok, err)
	}
	if _, err := Hash("another password 123", testParams); err != ErrBusy {
		t.Fatalf("Hash with a full queue: %v, want ErrBusy", err)
	}
	if err := VerifyDummy("x", testParams); err != ErrBusy {
		t.Fatalf("VerifyDummy with a full queue: %v, want ErrBusy", err)
	}
	for i := 0; i < maxQueued; i++ {
		<-hashQueue
	}
	// Once there is room the same check succeeds: being busy is not cached.
	if ok, err := Verify("correct horse battery", h); !ok || err != nil {
		t.Fatalf("after the queue drained: ok=%v err=%v", ok, err)
	}
	if err := VerifyDummy("x", testParams); err != nil {
		t.Fatalf("VerifyDummy after the queue drained: %v", err)
	}
}
