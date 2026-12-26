package modelapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

var ErrSecureStoreUnavailable = errors.New("system credential store unavailable; use session-only storage")

// SessionStore keeps secrets only in memory and is lost on exit.
type SessionStore struct {
	mu     sync.RWMutex
	values map[string]string
}

func (s *SessionStore) Get(_ context.Context, k string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.values[k]
	if !ok {
		return "", sql.ErrNoRows
	}
	return v, nil
}
func (s *SessionStore) Set(_ context.Context, k, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.values == nil {
		s.values = map[string]string{}
	}
	s.values[k] = v
	return nil
}
func (s *SessionStore) Delete(_ context.Context, k string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.values, k)
	return nil
}

// SystemStore uses the desktop Secret Service through secret-tool on Linux.
// Other systems explicitly report unavailable and must use a session store.
type SystemStore struct{}

func secretCmd(ctx context.Context, args ...string) (*exec.Cmd, error) {
	if runtime.GOOS != "linux" {
		return nil, ErrSecureStoreUnavailable
	}
	p, e := exec.LookPath("secret-tool")
	if e != nil {
		return nil, ErrSecureStoreUnavailable
	}
	return exec.CommandContext(ctx, p, args...), nil
}
func (SystemStore) Get(ctx context.Context, k string) (string, error) {
	cmd, e := secretCmd(ctx, "lookup", "application", "auto-photo", "reference", k)
	if e != nil {
		return "", e
	}
	b, e := cmd.Output()
	if e != nil {
		return "", ErrSecureStoreUnavailable
	}
	return strings.TrimSuffix(string(b), "\n"), nil
}
func (SystemStore) Set(ctx context.Context, k, v string) error {
	cmd, e := secretCmd(ctx, "store", "--label=Auto Photo", "application", "auto-photo", "reference", k)
	if e != nil {
		return e
	}
	cmd.Stdin = strings.NewReader(v)
	if cmd.Run() != nil {
		return ErrSecureStoreUnavailable
	}
	return nil
}
func (SystemStore) Delete(ctx context.Context, k string) error {
	cmd, e := secretCmd(ctx, "clear", "application", "auto-photo", "reference", k)
	if e != nil {
		return e
	}
	if cmd.Run() != nil {
		return ErrSecureStoreUnavailable
	}
	return nil
}

// Store persists connection metadata only; callers own the SQLite driver and DB.
type Store struct{ DB *sql.DB }

func (s Store) Init(ctx context.Context) error {
	_, e := s.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS model_connections (id TEXT PRIMARY KEY, version INTEGER NOT NULL, config TEXT NOT NULL); CREATE TABLE IF NOT EXISTS model_roles (role TEXT PRIMARY KEY, connection_id TEXT NOT NULL, version INTEGER NOT NULL)`)
	return e
}
func (s Store) Save(ctx context.Context, c Connection) error {
	if c.ID == "" || c.Version < 1 {
		return ErrInvalid
	}
	if _, e := endpoint(c); e != nil {
		return e
	}
	b, e := json.Marshal(c)
	if e != nil {
		return e
	}
	res, e := s.DB.ExecContext(ctx, `INSERT INTO model_connections(id,version,config) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET version=excluded.version, config=excluded.config WHERE excluded.version > model_connections.version`, c.ID, c.Version, string(b))
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e == nil && n == 0 {
		return ErrInvalid
	}
	return e
}
func (s Store) Get(ctx context.Context, id string) (Connection, error) {
	var c Connection
	var b string
	e := s.DB.QueryRowContext(ctx, `SELECT config FROM model_connections WHERE id=?`, id).Scan(&b)
	if e != nil {
		return c, e
	}
	e = json.Unmarshal([]byte(b), &c)
	return c, e
}
func (s Store) List(ctx context.Context) ([]Connection, error) {
	rows, e := s.DB.QueryContext(ctx, `SELECT config FROM model_connections ORDER BY id`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var all []Connection
	for rows.Next() {
		var b string
		var c Connection
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		if e = json.Unmarshal([]byte(b), &c); e != nil {
			return nil, e
		}
		all = append(all, c)
	}
	return all, rows.Err()
}
func (s Store) Delete(ctx context.Context, id string) error {
	tx, e := s.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `DELETE FROM model_roles WHERE connection_id=?`, id); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, `DELETE FROM model_connections WHERE id=?`, id); e != nil {
		return e
	}
	return tx.Commit()
}
func (s Store) SetRole(ctx context.Context, role, id string, version int64) error {
	if role == "" {
		return ErrInvalid
	}
	res, e := s.DB.ExecContext(ctx, `INSERT INTO model_roles(role,connection_id,version) SELECT ?,id,version FROM model_connections WHERE id=? AND version=? ON CONFLICT(role) DO UPDATE SET connection_id=excluded.connection_id,version=excluded.version`, role, id, version)
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e == nil && n == 0 {
		return sql.ErrNoRows
	}
	return e
}
func (s Store) Role(ctx context.Context, role string) (Connection, error) {
	var c Connection
	var b string
	e := s.DB.QueryRowContext(ctx, `SELECT c.config FROM model_roles r JOIN model_connections c ON c.id=r.connection_id AND c.version=r.version WHERE r.role=?`, role).Scan(&b)
	if e != nil {
		return c, e
	}
	e = json.Unmarshal([]byte(b), &c)
	return c, e
}
