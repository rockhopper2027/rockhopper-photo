// Package sqlite owns the private, single-user workspace and versioned journal.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	_ "github.com/mattn/go-sqlite3"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
)

type Store struct {
	DB   *sql.DB
	Root string
	lock *os.File
}

func Open(root string) (*Store, error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New("数据目录必须是绝对路径")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(root, "workspace.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		lock.Close()
		return nil, errors.New("此图库已由另一个窗口打开")
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(root, "library.db")}
	// Reserve the writer before reading inside a write transaction. Otherwise
	// another checkpoint can invalidate the read snapshot before its upgrade,
	// which returns SQLITE_BUSY_SNAPSHOT without waiting for busy_timeout.
	db, err := sql.Open("sqlite3", u.String()+"?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=on&_synchronous=FULL&_txlock=immediate")
	if err != nil {
		lock.Close()
		return nil, err
	}
	s := &Store{db, root, lock}
	db.SetMaxOpenConns(5)
	if err = s.migrate(); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate() error {
	var v int
	if err := s.DB.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v > 1 {
		return errors.New("此图库由更新版本创建，请升级客户端")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("CREATE VIRTUAL TABLE temp.fts_check USING fts5(t,tokenize='trigram'); DROP TABLE temp.fts_check"); err != nil {
		return fmt.Errorf("需要启用 SQLite FTS5 trigram: %w", err)
	}
	if v == 0 {
		_, err = tx.Exec(`CREATE TABLE app_records(kind TEXT NOT NULL, id INTEGER NOT NULL, data BLOB NOT NULL, PRIMARY KEY(kind,id)); PRAGMA user_version=1`)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) Close() error { defer s.lock.Close(); return s.DB.Close() }

func (s *Store) Put(kind string, id int64, val any) error {
	b, err := json.Marshal(val)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec("INSERT INTO app_records(kind,id,data) VALUES(?,?,?) ON CONFLICT(kind,id) DO UPDATE SET data=excluded.data", kind, id, b)
	return err
}
func (s *Store) Get(kind string, id int64, out any) error {
	var b []byte
	if err := s.DB.QueryRow("SELECT data FROM app_records WHERE kind=? AND id=?", kind, id).Scan(&b); err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}
func (s *Store) Each(ctx context.Context, kind string, limit int, visit func([]byte) error) error {
	rows, err := s.DB.QueryContext(ctx, "SELECT data FROM app_records WHERE kind=? ORDER BY id DESC LIMIT ?", kind, limit)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return err
		}
		if err := visit(b); err != nil {
			return err
		}
	}
	return rows.Err()
}
func (s *Store) Clear(kind string) error {
	_, err := s.DB.Exec("DELETE FROM app_records WHERE kind=?", kind)
	return err
}
