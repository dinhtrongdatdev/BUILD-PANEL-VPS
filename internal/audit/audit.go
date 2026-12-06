// Package audit is the panel's append-only action log. Each row stores the
// hash of the row before it, so editing or deleting any past row breaks the
// chain and Verify reports where.
package audit

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpanel/internal/validate"
)

// Entry is one thing that happened.
type Entry struct {
	Actor  string // panel username, or "system" / "cli"
	IP     string
	Action string // dotted, e.g. "auth.login"
	Target string
	Detail string
	OK     bool
}

// Row is a stored entry.
type Row struct {
	ID   int64
	Time int64
	Entry
}

type Log struct {
	db  *sql.DB
	mu  sync.Mutex
	now func() time.Time
}

func New(db *sql.DB) *Log { return &Log{db: db, now: time.Now} }

// genesis is the prev_hash of the first row.
const genesis = "0000000000000000000000000000000000000000000000000000000000000000"

func chainHash(prev string, ts int64, e Entry) string {
	h := sha256.New()
	put := func(s string) {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	put(prev)
	put(strconv.FormatInt(ts, 10))
	put(e.Actor)
	put(e.IP)
	put(e.Action)
	put(e.Target)
	put(e.Detail)
	if e.OK {
		put("1")
	} else {
		put("0")
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Append adds an entry to the end of the chain.
func (l *Log) Append(ctx context.Context, e Entry) error {
	e.Actor = validate.Clip(e.Actor, 64)
	e.IP = validate.Clip(e.IP, 64)
	e.Action = validate.Clip(e.Action, 64)
	e.Target = validate.Clip(e.Target, 512)
	e.Detail = validate.Clip(e.Detail, 2048)

	l.mu.Lock()
	defer l.mu.Unlock()
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	prev := genesis
	err = tx.QueryRowContext(ctx, "SELECT hash FROM audit ORDER BY id DESC LIMIT 1").Scan(&prev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	ts := l.now().Unix()
	ok := 0
	if e.OK {
		ok = 1
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO audit(ts, actor, ip, action, target, detail, ok, prev_hash, hash)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ts, e.Actor, e.IP, e.Action, e.Target, e.Detail, ok, prev, chainHash(prev, ts, e))
	if err != nil {
		return err
	}
	return tx.Commit()
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// List returns up to limit rows with id < before (0 means newest), newest
// first, optionally filtered by a substring match on any text column.
func (l *Log) List(ctx context.Context, before int64, limit int, q string) ([]Row, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	where := []string{"1=1"}
	args := []any{}
	if before > 0 {
		where = append(where, "id < ?")
		args = append(args, before)
	}
	if q = strings.TrimSpace(q); q != "" {
		pat := "%" + likeEscape(q) + "%"
		where = append(where, `(actor LIKE ? ESCAPE '\' OR ip LIKE ? ESCAPE '\' OR action LIKE ? ESCAPE '\' OR target LIKE ? ESCAPE '\' OR detail LIKE ? ESCAPE '\')`)
		args = append(args, pat, pat, pat, pat, pat)
	}
	args = append(args, limit)
	rows, err := l.db.QueryContext(ctx,
		"SELECT id, ts, actor, ip, action, target, detail, ok FROM audit WHERE "+
			strings.Join(where, " AND ")+" ORDER BY id DESC LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		var r Row
		var ok int
		if err := rows.Scan(&r.ID, &r.Time, &r.Actor, &r.IP, &r.Action, &r.Target, &r.Detail, &ok); err != nil {
			return nil, err
		}
		r.OK = ok == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

// Verify walks the whole chain. brokenAt is the id of the first row whose
// stored hash or link does not match, or 0 when the chain is intact.
func (l *Log) Verify(ctx context.Context) (ok bool, count, brokenAt int64, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rows, err := l.db.QueryContext(ctx,
		"SELECT id, ts, actor, ip, action, target, detail, ok, prev_hash, hash FROM audit ORDER BY id ASC")
	if err != nil {
		return false, 0, 0, err
	}
	defer rows.Close()
	prev := genesis
	var lastID int64
	for rows.Next() {
		var (
			id, ts            int64
			e                 Entry
			okInt             int
			prevHash, rowHash string
		)
		if err := rows.Scan(&id, &ts, &e.Actor, &e.IP, &e.Action, &e.Target, &e.Detail, &okInt, &prevHash, &rowHash); err != nil {
			return false, count, 0, err
		}
		e.OK = okInt == 1
		count++
		// A gap in ids means a row was deleted from the middle.
		if prevHash != prev || rowHash != chainHash(prev, ts, e) || (lastID != 0 && id != lastID+1) {
			return false, count, id, nil
		}
		prev, lastID = rowHash, id
	}
	return true, count, 0, rows.Err()
}
