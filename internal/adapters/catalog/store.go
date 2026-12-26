package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

var ErrSourceChanged = errors.New("source revision changed")
var ErrSourceUnavailable = errors.New("source unavailable")
var ErrLocationInUse = errors.New("location is registered to another photo")

const schema = `
CREATE TABLE IF NOT EXISTS catalog_photos (
 id INTEGER PRIMARY KEY, dir TEXT NOT NULL, name TEXT NOT NULL, path TEXT NOT NULL,
 format TEXT NOT NULL, revision TEXT NOT NULL, camera TEXT NOT NULL, problem TEXT NOT NULL,
 width INTEGER NOT NULL, height INTEGER NOT NULL, orientation INTEGER NOT NULL, taken INTEGER,
 available INTEGER NOT NULL DEFAULT 1, current INTEGER NOT NULL DEFAULT 1,
 removed INTEGER NOT NULL DEFAULT 0, exported INTEGER NOT NULL DEFAULT 0,
 stars INTEGER NOT NULL DEFAULT 0, flag TEXT NOT NULL DEFAULT '', edit_status TEXT NOT NULL DEFAULT '',
 tags TEXT NOT NULL DEFAULT '[]', vetoes TEXT NOT NULL DEFAULT '[]', size INTEGER NOT NULL, modified INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS catalog_current_path ON catalog_photos(path) WHERE current=1;
CREATE INDEX IF NOT EXISTS catalog_source_history ON catalog_photos(path,revision);
CREATE INDEX IF NOT EXISTS catalog_directory ON catalog_photos(dir, current);
CREATE INDEX IF NOT EXISTS catalog_taken ON catalog_photos(removed, taken, id);
CREATE INDEX IF NOT EXISTS catalog_name ON catalog_photos(removed, name COLLATE NOCASE, id);
CREATE INDEX IF NOT EXISTS catalog_camera ON catalog_photos(camera);
CREATE INDEX IF NOT EXISTS catalog_format ON catalog_photos(format);
CREATE INDEX IF NOT EXISTS catalog_flags ON catalog_photos(flag, edit_status);
CREATE INDEX IF NOT EXISTS catalog_stars ON catalog_photos(removed, stars, id);
CREATE TABLE IF NOT EXISTS catalog_recognition (
 id INTEGER PRIMARY KEY, photo INTEGER NOT NULL, revision TEXT NOT NULL,
 connection TEXT NOT NULL, model TEXT NOT NULL, requirement TEXT NOT NULL, prompt TEXT NOT NULL, rules TEXT NOT NULL,
 created INTEGER NOT NULL, description TEXT NOT NULL, tags TEXT NOT NULL, uncertain TEXT NOT NULL,
 evidence TEXT NOT NULL, problem TEXT NOT NULL,
 UNIQUE(photo, revision, connection, model, requirement, prompt, rules)
);
CREATE INDEX IF NOT EXISTS catalog_recognition_latest ON catalog_recognition(photo,revision,created DESC,id DESC);
CREATE TABLE IF NOT EXISTS catalog_latest (photo INTEGER PRIMARY KEY, recognition INTEGER NOT NULL);
CREATE VIRTUAL TABLE IF NOT EXISTS catalog_descriptions USING fts5(description, tokenize='trigram');
CREATE TABLE IF NOT EXISTS catalog_tags (
 photo INTEGER NOT NULL, label TEXT NOT NULL, source INTEGER NOT NULL,
 PRIMARY KEY (photo,label,source)
);
CREATE INDEX IF NOT EXISTS catalog_label ON catalog_tags(label,photo);
CREATE TABLE IF NOT EXISTS catalog_smart_albums (id INTEGER PRIMARY KEY, name TEXT NOT NULL, query TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS catalog_albums (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS catalog_album_items (album INTEGER NOT NULL, photo INTEGER NOT NULL, PRIMARY KEY (album,photo));
CREATE TABLE IF NOT EXISTS catalog_undo (id INTEGER PRIMARY KEY CHECK (id=1), snapshot TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS catalog_schema (version INTEGER PRIMARY KEY);
INSERT OR IGNORE INTO catalog_schema(version) VALUES(1);
`

func New(db *sql.DB) (*Catalog, error) {
	if db == nil {
		return nil, errors.New("catalog database is required")
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(schema); err != nil {
		return nil, fmt.Errorf("initialize catalog and FTS5 trigram: %w", err)
	}
	var version int
	if err = tx.QueryRow("SELECT MAX(version) FROM catalog_schema").Scan(&version); err != nil {
		return nil, err
	}
	if version != 1 {
		return nil, fmt.Errorf("unsupported catalog schema %d", version)
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &Catalog{db: db, importGate: make(chan struct{}, 1)}, nil
}

const photoColumns = "p.id,p.path,p.name,p.format,p.revision,p.camera,p.problem,p.width,p.height,p.orientation,p.taken,p.available,p.removed,p.exported,p.stars,p.flag,p.edit_status,p.tags"

type scanner interface{ Scan(...any) error }

func scanPhoto(row scanner) (Photo, error) {
	return scanPhotoColumns(row, nil, nil)
}

func scanPhotoColumns(row scanner, leading, trailing []any) (Photo, error) {
	var p Photo
	var taken sql.NullInt64
	var tags string
	targets := []any{&p.ID, &p.Path, &p.Name, &p.Format, &p.Revision, &p.Camera, &p.Error, &p.Width, &p.Height, &p.Orientation, &taken, &p.Available, &p.Removed, &p.Exported, &p.Stars, &p.Flag, &p.EditStatus, &tags}
	if err := row.Scan(append(append(leading, targets...), trailing...)...); err != nil {
		return Photo{}, err
	}
	if taken.Valid {
		p.TakenAt = time.Unix(0, taken.Int64).UTC()
	}
	if err := json.Unmarshal([]byte(tags), &p.Tags); err != nil {
		return Photo{}, err
	}
	return p, nil
}

func (c *Catalog) Get(ctx context.Context, id int64) (Photo, error) {
	return scanPhoto(c.db.QueryRowContext(ctx, "SELECT "+photoColumns+" FROM catalog_photos p WHERE p.id=?", id))
}

func nullableStamp(stamp time.Time) any {
	if stamp.IsZero() {
		return nil
	}
	return stamp.UnixNano()
}

func jsonValue(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}
