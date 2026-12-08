package core

import (
	"context"
	"strings"
	"time"
	"unicode"

	"vpanel/internal/auth"
	"vpanel/internal/rpc"
)

// The Linux root account's password, from Settings. It matters for the VPS
// provider's console, `su`, and SSH when sshd lets root in with a password.

func (c *Core) rootInfo(ctx context.Context) rpc.RootInfo {
	info := rpc.RootInfo{}
	if c.dev {
		return info
	}
	// passwd -S root: "root P 2026-12-07 0 99999 7 -1" (older shadow:
	// "root P 12/07/2026 …").
	if res, err := c.run.Run(ctx, "passwd", "-S", "root"); err == nil {
		f := strings.Fields(res.Stdout)
		if len(f) >= 3 {
			info.Status = f[1]
			for _, layout := range []string{"2006-01-02", "01/02/2006"} {
				if t, err := time.Parse(layout, f[2]); err == nil {
					info.Changed = t.Unix()
					break
				}
			}
		}
	}
	if res, err := c.run.Run(ctx, "sshd", "-T"); err == nil {
		for _, l := range strings.Split(res.Stdout, "\n") {
			f := strings.Fields(strings.ToLower(l))
			if len(f) != 2 {
				continue
			}
			switch f[0] {
			case "permitrootlogin":
				info.SSHRootLogin = f[1]
			case "passwordauthentication", "kbdinteractiveauthentication":
				info.SSHPasswordAuth = info.SSHPasswordAuth || f[1] == "yes"
			}
		}
	}
	return info
}

func (c *Core) rootInfoGet(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.RootInfo, error) {
	info := c.rootInfo(ctx)
	return &info, nil
}

// checkRootPassword applies the rules stated in rpc.RootPasswordReq.
func checkRootPassword(pw string) error {
	n := len([]rune(pw))
	if n < 12 || n > 128 {
		return rpc.Invalid("Mật khẩu phải từ 12 đến 128 ký tự")
	}
	var lower, upper, digit, other bool
	for _, r := range pw {
		switch {
		case unicode.IsControl(r):
			return rpc.Invalid("Mật khẩu không được chứa ký tự điều khiển hay xuống dòng")
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		default:
			other = true
		}
	}
	classes := 0
	for _, b := range []bool{lower, upper, digit, other} {
		if b {
			classes++
		}
	}
	if n < 20 && classes < 3 {
		return rpc.Invalid("Mật khẩu dưới 20 ký tự cần có ít nhất 3 loại: chữ thường, chữ hoa, chữ số, ký hiệu")
	}
	return nil
}

func (c *Core) rootPassword(ctx context.Context, call *rpc.Call, req *rpc.RootPasswordReq) (*rpc.RootPasswordResp, error) {
	if c.dev {
		return nil, rpc.Invalid("Không đổi mật khẩu root trên máy phát triển")
	}
	pw, shown := req.Password, ""
	if req.Generate {
		var err error
		if pw, err = auth.RandomString(24, auth.AlphaNum); err != nil {
			return nil, err
		}
		shown = pw
	} else if err := checkRootPassword(pw); err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// chpasswd reads "user:password" on standard input: the password never
	// appears in a process list or a log.
	_, err := c.run.RunInput(cctx, "root:"+pw+"\n", "chpasswd")
	detail := "đặt mật khẩu mới"
	if req.Generate {
		detail = "tạo mật khẩu ngẫu nhiên"
	}
	c.record(ctx, call, "system.root_password", "root", detail, err == nil)
	if err != nil {
		return nil, rpc.Invalid("Không đổi được mật khẩu root: " + firstLineOf(err))
	}
	return &rpc.RootPasswordResp{Password: shown, Info: c.rootInfo(ctx)}, nil
}
