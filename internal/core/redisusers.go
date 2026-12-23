package core

import (
	"context"
	"strings"

	"vpanel/internal/auth"
	"vpanel/internal/redisd"
	"vpanel/internal/rpc"
)

// Each Go project can get its own Redis user, limited to its key prefix.

func redisUserView(u redisd.User, project bool) rpc.RedisUser {
	return rpc.RedisUser{Name: u.Name, Prefix: u.Prefix, Password: u.Password, URL: u.URL(), Created: u.Created, Project: project}
}

func (c *Core) redisUsers(ctx context.Context, _ *rpc.Call, _ *rpc.Empty) (*rpc.RedisUsersResp, error) {
	if _, ok := c.redis.Installed(ctx); !ok && !c.dev {
		return nil, errNotInstalled
	}
	s, err := c.redisSettings(ctx)
	if err != nil {
		return nil, err
	}
	out := &rpc.RedisUsersResp{Users: []rpc.RedisUser{}}
	for _, u := range s.Users {
		_, _, perr := c.loadProject(ctx, u.Name)
		out.Users = append(out.Users, redisUserView(u, perr == nil))
	}
	return out, nil
}

func (c *Core) redisUserSet(ctx context.Context, call *rpc.Call, req *rpc.RedisUserSetReq) (*rpc.RedisUser, error) {
	if _, ok := c.redis.Installed(ctx); !ok && !c.dev {
		return nil, errNotInstalled
	}
	proj, _, err := c.loadProject(ctx, req.Name)
	if err != nil {
		return nil, rpc.Invalid("Không có Go project tên " + req.Name)
	}
	s, err := c.redisSettings(ctx)
	if err != nil {
		return nil, err
	}
	prefix := strings.TrimSpace(req.Prefix)
	if prefix == "" {
		prefix = req.Name + ":"
	}
	idx := -1
	for i, u := range s.Users {
		if u.Name == req.Name {
			idx = i
		}
	}
	u := redisd.User{Name: req.Name, Prefix: prefix, Created: c.now().Unix()}
	if idx >= 0 {
		u.Password, u.Created = s.Users[idx].Password, s.Users[idx].Created
	}
	if u.Password == "" || req.Rotate {
		if u.Password, err = auth.RandomString(32, auth.AlphaNum); err != nil {
			return nil, err
		}
	}
	if err := u.Validate(); err != nil {
		return nil, rpc.Invalid(err.Error())
	}
	// Two users with the same prefix would see each other's keys.
	for i, o := range s.Users {
		if i != idx && (strings.HasPrefix(o.Prefix, u.Prefix) || strings.HasPrefix(u.Prefix, o.Prefix)) {
			return nil, rpc.Invalid("Tiền tố " + u.Prefix + " trùng với của user " + o.Name)
		}
	}
	for _, o := range c.redisOwners(ctx, s) {
		if o.Site != "" && (strings.HasPrefix(o.prefix, u.Prefix) || strings.HasPrefix(u.Prefix, o.prefix)) {
			return nil, rpc.Invalid("Tiền tố " + u.Prefix + " trùng với của website " + o.Site)
		}
	}
	if idx >= 0 {
		s.Users[idx] = u
	} else {
		s.Users = append(s.Users, u)
	}
	if !c.dev {
		if err := c.redis.ApplyUsers(ctx, s, nil); err != nil {
			c.record(ctx, call, "redis.user", u.Name, firstLineOf(err), false)
			return nil, rpc.Invalid(err.Error())
		}
	}
	if err := c.db.SetSettingJSON(ctx, keyRedis, s); err != nil {
		return nil, err
	}
	detail := "tiền tố " + u.Prefix
	if req.Rotate {
		detail += ", đổi mật khẩu"
	}
	c.record(ctx, call, "redis.user", u.Name, detail, true)
	if req.SetEnv {
		env := map[string]string{"REDIS_URL": u.URL(), "REDIS_USERNAME": u.Name, "REDIS_PASSWORD": u.Password, "REDIS_KEY_PREFIX": u.Prefix}
		var next []rpc.EnvVar
		for _, e := range proj.Env {
			if _, ours := env[e.Key]; !ours {
				next = append(next, e)
			}
		}
		for _, k := range []string{"REDIS_URL", "REDIS_USERNAME", "REDIS_PASSWORD", "REDIS_KEY_PREFIX"} {
			next = append(next, rpc.EnvVar{Key: k, Value: env[k]})
		}
		proj.Env = next
		if _, err := c.projectsUpdate(ctx, call, &proj); err != nil {
			return nil, err
		}
	}
	v := redisUserView(u, true)
	return &v, nil
}

func (c *Core) redisUserDelete(ctx context.Context, call *rpc.Call, req *rpc.RedisUserDeleteReq) (*rpc.Empty, error) {
	if err := c.removeRedisUser(ctx, req.Name); err != nil {
		return nil, err
	}
	c.record(ctx, call, "redis.user_delete", req.Name, "", true)
	return &rpc.Empty{}, nil
}

// removeRedisUser deletes a project's Redis user if it has one.
func (c *Core) removeRedisUser(ctx context.Context, name string) error {
	s, err := c.redisSettings(ctx)
	if err != nil {
		return err
	}
	var keep []redisd.User
	found := false
	for _, u := range s.Users {
		if u.Name == name {
			found = true
			continue
		}
		keep = append(keep, u)
	}
	if !found {
		return rpc.ErrNotFound
	}
	s.Users = keep
	if _, ok := c.redis.Installed(ctx); ok && !c.dev {
		if err := c.redis.ApplyUsers(ctx, s, []string{name}); err != nil {
			return rpc.Invalid(err.Error())
		}
	}
	return c.db.SetSettingJSON(ctx, keyRedis, s)
}
