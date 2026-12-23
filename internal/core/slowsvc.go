package core

import (
	"context"
	"errors"
	"strings"
	"time"

	"vpanel/internal/jobs"
	"vpanel/internal/rpc"
	"vpanel/internal/validate"
)

// "Truy vấn chậm": the queries that cost MariaDB the most time, and the
// index that would help.

const (
	slowListed   = 30
	indexJobKey  = "mariadb-index"
	indexJobTime = 6 * time.Hour
)

func (c *Core) mariaSlow(ctx context.Context, _ *rpc.Call, req *rpc.MariaDBSlowReq) (*rpc.MariaDBSlowResp, error) {
	if req.Hours == 0 {
		req.Hours = 24
	}
	if req.Hours < 1 || req.Hours > 168 {
		return nil, rpc.Invalid("Khoảng thời gian phải từ 1 đến 168 giờ")
	}
	if _, ok := c.maria.Installed(ctx); !ok {
		return nil, errNotInstalled
	}
	r, err := c.maria.Slow(ctx, c.now().Add(-time.Duration(req.Hours)*time.Hour), slowListed)
	if err != nil {
		return nil, dbFail(err)
	}
	out := &rpc.MariaDBSlowResp{On: r.On, LimitMs: r.LimitSec * 1000, Total: r.Total, Queries: []rpc.MariaDBSlowQuery{}, Job: c.jobs.Latest(indexJobKey)}
	for i, q := range r.Queries {
		a := r.Advice[i]
		v := rpc.MariaDBSlowQuery{ID: q.ID, Database: q.DB, Text: q.Text, Count: q.Count, TotalSec: q.TotalSec,
			AvgMs: q.TotalSec * 1000 / float64(q.Count), MaxMs: q.MaxSec * 1000, Examined: q.Examined, Sent: q.Sent,
			FullScan: q.FullScan, Last: q.Last, Table: a.Table, TableRows: a.Rows, Columns: a.Columns, Note: a.Note}
		if v.Columns == nil {
			v.Columns = []string{}
		}
		out.Queries = append(out.Queries, v)
	}
	return out, nil
}

func (c *Core) mariaIndex(ctx context.Context, call *rpc.Call, req *rpc.MariaDBIndexReq) (*rpc.JobStartResp, error) {
	if _, ok := c.maria.Installed(ctx); !ok {
		return nil, errNotInstalled
	}
	if len(req.Columns) == 0 || len(req.Columns) > 4 {
		return nil, rpc.Invalid("Index cần từ 1 đến 4 cột")
	}
	actor, ip := "", call.Meta.ClientIP
	if call.Session != nil {
		actor = call.Session.Username
	}
	by := &rpc.Call{Meta: rpc.Meta{ClientIP: ip}, Session: &rpc.Session{Username: actor}}
	what := validate.Clip(req.Database+"."+req.Table+" ("+strings.Join(req.Columns, ", ")+")", 300)
	j, err := c.jobs.Start("mariadb-index", indexJobKey, "Tạo index cho "+validate.Clip(req.Table, 64), func(ctx context.Context, log jobs.Log) error {
		ctx, cancel := context.WithTimeout(ctx, indexJobTime)
		defer cancel()
		_, err := c.maria.AddIndex(ctx, log, req.Database, req.Table, req.Columns)
		return err
	}, func(err error) {
		detail := what
		if err != nil {
			detail += ": " + firstLineOf(err)
		}
		c.record(context.Background(), by, "mariadb.index", req.Database, detail, err == nil)
	})
	if errors.Is(err, jobs.ErrBusy) {
		return nil, rpc.Invalid("Đang tạo một index khác: hãy đợi xong rồi tạo tiếp")
	}
	if err != nil {
		return nil, err
	}
	return &rpc.JobStartResp{Job: j}, nil
}
