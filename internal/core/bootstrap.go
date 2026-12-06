package core

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"math/big"
	"net"
	"strconv"
	"time"

	"vpanel/internal/auth"
	"vpanel/internal/store"
	"vpanel/internal/sysinfo"
	"vpanel/internal/tuner"
	"vpanel/internal/validate"
)

// BootstrapOptions lets the installer pin values that are otherwise random.
type BootstrapOptions struct {
	Port     int    // 0 = pick a free random port
	Entrance string // "" = random
	Username string // "" = "admin"
}

// BootstrapResult reports what the panel is reachable with. Password is only
// set when the admin account was created by this call: it is never stored in
// clear and cannot be shown again.
type BootstrapResult struct {
	Port        int
	Entrance    string
	Username    string
	Password    string
	Fingerprint string
}

// Bootstrap makes sure the database holds everything the panel needs to
// start: port, entrance, gate key, TLS certificate, tuning plan and an admin
// account. It only fills in what is missing, so it is safe to run again.
func Bootstrap(ctx context.Context, db *store.DB, opt BootstrapOptions) (*BootstrapResult, error) {
	res := &BootstrapResult{}

	// Hardware and plan are refreshed every time: the VPS may have been resized.
	plan, err := RefreshPlan(ctx, db)
	if err != nil {
		return nil, err
	}

	// Port.
	if v, ok, err := db.Setting(ctx, store.KeyPanelPort); err != nil {
		return nil, err
	} else if ok && opt.Port == 0 {
		res.Port, _ = strconv.Atoi(v)
	} else {
		port := opt.Port
		if port == 0 {
			if port, err = randomFreePort(); err != nil {
				return nil, err
			}
		}
		if err := validate.UnprivilegedPort(port); err != nil {
			return nil, err
		}
		if err := db.SetSetting(ctx, store.KeyPanelPort, strconv.Itoa(port)); err != nil {
			return nil, err
		}
		res.Port = port
	}

	// Entrance.
	if v, ok, err := db.Setting(ctx, store.KeyEntrance); err != nil {
		return nil, err
	} else if ok && opt.Entrance == "" {
		res.Entrance = v
	} else {
		ent := opt.Entrance
		if ent == "" {
			if ent, err = auth.RandomString(12, auth.AlphaNum); err != nil {
				return nil, err
			}
		}
		if err := validate.Entrance(ent); err != nil {
			return nil, err
		}
		if err := db.SetSetting(ctx, store.KeyEntrance, ent); err != nil {
			return nil, err
		}
		res.Entrance = ent
	}

	// Gate key (signs the cookie that proves the entrance was visited).
	if _, ok, err := db.Setting(ctx, store.KeyGateKey); err != nil {
		return nil, err
	} else if !ok {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		if err := db.SetSetting(ctx, store.KeyGateKey, base64.StdEncoding.EncodeToString(b)); err != nil {
			return nil, err
		}
	}

	// TLS certificate.
	cert, ok, err := db.Setting(ctx, store.KeyTLSCert)
	if err != nil {
		return nil, err
	}
	if !ok {
		var key string
		if cert, key, err = selfSignedCert(); err != nil {
			return nil, err
		}
		if err := db.SetSetting(ctx, store.KeyTLSCert, cert); err != nil {
			return nil, err
		}
		if err := db.SetSetting(ctx, store.KeyTLSKey, key); err != nil {
			return nil, err
		}
	}
	res.Fingerprint, _ = CertFingerprint(cert)

	if _, ok, _ := db.Setting(ctx, store.KeySessionIdle); !ok {
		if err := db.SetSetting(ctx, store.KeySessionIdle, "1800"); err != nil {
			return nil, err
		}
	}

	// Admin account.
	var n int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		username := opt.Username
		if username == "" {
			username = "admin"
		}
		if err := validate.Username(username); err != nil {
			return nil, err
		}
		pw, err := auth.RandomPassword(20)
		if err != nil {
			return nil, err
		}
		hash, err := auth.Hash(pw, argonParams(plan))
		if err != nil {
			return nil, err
		}
		now := time.Now().Unix()
		if _, err := db.ExecContext(ctx,
			"INSERT INTO users(username, pass_hash, created_at, updated_at) VALUES(?, ?, ?, ?)",
			username, hash, now, now); err != nil {
			return nil, err
		}
		res.Username, res.Password = username, pw
	} else {
		if err := db.QueryRowContext(ctx, "SELECT username FROM users ORDER BY id LIMIT 1").Scan(&res.Username); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// RefreshPlan re-reads the hardware, recomputes the tuning plan under the
// stored profile and saves both.
func RefreshPlan(ctx context.Context, db *store.DB) (tuner.Plan, error) {
	f := sysinfo.Hardware()
	hw := tuner.Hardware{
		Cores:       f.Cores,
		MemTotalMB:  f.MemTotalMB,
		SwapTotalMB: f.SwapTotalMB,
		DiskTotalGB: f.DiskTotalGB,
		DiskFreeGB:  f.DiskFreeGB,
		Rotational:  f.Rotational,
	}
	profile := tuner.ProfileBalanced
	if v, ok, err := db.Setting(ctx, store.KeyProfile); err != nil {
		return tuner.Plan{}, err
	} else if ok && tuner.ValidProfile(tuner.Profile(v)) {
		profile = tuner.Profile(v)
	}
	plan := tuner.Compute(hw, profile)
	if err := db.SetSettingJSON(ctx, store.KeyHardware, hw); err != nil {
		return plan, err
	}
	if err := db.SetSettingJSON(ctx, store.KeyPlan, plan); err != nil {
		return plan, err
	}
	return plan, nil
}

func argonParams(p tuner.Plan) auth.Params {
	if p.Panel.Argon2MemoryKiB == 0 {
		return auth.DefaultParams
	}
	return auth.Params{MemoryKiB: p.Panel.Argon2MemoryKiB, Time: p.Panel.Argon2Time, Threads: p.Panel.Argon2Threads}
}

// randomFreePort picks an unused TCP port in a range that avoids well-known
// services and the Linux ephemeral range.
func randomFreePort() (int, error) {
	const lo, hi = 20000, 32000
	for i := 0; i < 50; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(hi-lo))
		if err != nil {
			return 0, err
		}
		port := lo + int(n.Int64())
		l, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err != nil {
			continue
		}
		l.Close()
		return port, nil
	}
	return 0, fmt.Errorf("core: no free port found")
}
