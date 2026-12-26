package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"autophoto/internal/adapters/media"
)

type imported struct {
	name, path, format, revision, problem string
	meta                                  media.Metadata
	size, modified                        int64
}

type cancellableReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r cancellableReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(b)
}

func contentRevision(ctx context.Context, file *os.File) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	hash := sha256.New()
	if _, err := io.CopyBuffer(hash, cancellableReader{ctx, file}, make([]byte, 256<<10)); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func openRegular(root *os.Root, name string) (*os.File, os.FileInfo, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("source is not a regular file")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		file.Close()
		return nil, nil, ErrSourceChanged
	}
	return file, opened, nil
}

func unchanged(root *os.Root, name string, original os.FileInfo) bool {
	current, err := root.Lstat(name)
	return err == nil && current.Mode().IsRegular() && os.SameFile(original, current) && original.Size() == current.Size() && original.ModTime() == current.ModTime()
}

func sourceInfo(ctx context.Context, root *os.Root, dir, name, format string) (imported, error) {
	item := imported{name: name, path: filepath.Join(dir, name), format: format}
	file, stat, err := openRegular(root, name)
	if err != nil {
		return item, err
	}
	defer file.Close()
	item.meta, err = media.InspectFile(ctx, file, name)
	if err != nil {
		item.problem = err.Error()
	}
	item.revision, err = contentRevision(ctx, file)
	if err != nil {
		return item, err
	}
	if !unchanged(root, name, stat) {
		return item, ErrSourceChanged
	}
	item.size, item.modified = stat.Size(), stat.ModTime().UnixNano()
	return item, nil
}

func photoFormat(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if ext == ".jpg" || ext == ".jpeg" {
		return "JPEG"
	}
	if media.IsRAW(name) {
		return strings.ToUpper(strings.TrimPrefix(ext, "."))
	}
	return ""
}

func folder(path string) (string, error) {
	dir, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	return dir, nil
}

func (c *Catalog) Import(ctx context.Context, path string, progress func(ImportResult)) (ImportResult, error) {
	var result ImportResult
	select {
	case c.importGate <- struct{}{}:
	case <-ctx.Done():
		return result, ctx.Err()
	}
	defer func() { <-c.importGate }()
	dir, err := folder(path)
	if err != nil {
		return result, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		if os.IsNotExist(err) {
			rows, dbErr := c.db.ExecContext(ctx, "UPDATE catalog_photos SET available=0 WHERE dir=? AND available=1 AND current=1", dir)
			if dbErr != nil {
				return result, dbErr
			}
			n, _ := rows.RowsAffected()
			result.Missing = int(n)
		}
		return result, err
	}
	defer root.Close()
	files, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return result, err
	}
	seen := make(map[string]bool, len(files))
	batch := make([]imported, 0, 16)
	firstBatch := true
	commit := func() error {
		if len(batch) == 0 {
			return nil
		}
		tx, err := c.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var counts ImportResult
		for _, item := range batch {
			added, updated, err := saveImported(ctx, tx, dir, item)
			if err != nil {
				return err
			}
			switch {
			case added:
				counts.Added++
			case updated:
				counts.Updated++
			default:
				counts.Duplicates++
			}
			if item.problem != "" {
				counts.Damaged++
			}
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		result.Added += counts.Added
		result.Updated += counts.Updated
		result.Damaged += counts.Damaged
		result.Duplicates += counts.Duplicates
		batch = batch[:0]
		firstBatch = false
		if progress != nil {
			progress(result)
		}
		return nil
	}
	for _, entry := range files {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		if !entry.Type().IsRegular() {
			continue
		}
		format := photoFormat(entry.Name())
		if format == "" {
			continue
		}
		item, err := sourceInfo(ctx, root, dir, entry.Name(), format)
		if err != nil {
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			if errors.Is(err, ErrSourceChanged) || os.IsNotExist(err) {
				continue
			}
			item.problem = "unable to read source"
		}
		seen[entry.Name()] = true
		batch = append(batch, item)
		if len(batch) >= 16 || (progress != nil && firstBatch) {
			if err = commit(); err != nil {
				return result, err
			}
		}
	}
	if err = commit(); err != nil {
		return result, err
	}
	rows, err := c.db.QueryContext(ctx, "SELECT id,name FROM catalog_photos WHERE dir=? AND available=1 AND current=1", dir)
	if err != nil {
		return result, err
	}
	type missingFile struct {
		id   int64
		name string
	}
	var missing []missingFile
	for rows.Next() {
		var id int64
		var name string
		if err = rows.Scan(&id, &name); err != nil {
			rows.Close()
			return result, err
		}
		if !seen[name] {
			missing = append(missing, missingFile{id: id, name: name})
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	if len(missing) > 0 {
		tx, err := c.db.BeginTx(ctx, nil)
		if err != nil {
			return result, err
		}
		defer tx.Rollback()
		var affected int64
		for _, item := range missing {
			r, err := tx.ExecContext(ctx, "UPDATE catalog_photos SET available=0 WHERE id=? AND dir=? AND name=? AND current=1 AND available=1", item.id, dir, item.name)
			if err != nil {
				return result, err
			}
			n, err := r.RowsAffected()
			if err != nil {
				return result, err
			}
			affected += n
		}
		if err = tx.Commit(); err != nil {
			return result, err
		}
		result.Missing = int(affected)
		if progress != nil {
			progress(result)
		}
	}
	return result, nil
}

func saveImported(ctx context.Context, tx *sql.Tx, dir string, item imported) (bool, bool, error) {
	var id int64
	var revision, problem string
	var available bool
	err := tx.QueryRowContext(ctx, "SELECT id,revision,problem,available FROM catalog_photos WHERE path=? AND current=1", item.path).Scan(&id, &revision, &problem, &available)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, false, err
	}
	w, h := item.meta.Width, item.meta.Height
	if item.meta.Orientation >= 5 {
		w, h = h, w
	}
	if id != 0 && (revision == item.revision || item.revision == "" || revision == "") {
		if item.revision == "" {
			_, err = tx.ExecContext(ctx, "UPDATE catalog_photos SET available=0,problem=? WHERE id=?", item.problem, id)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE catalog_photos SET revision=?, problem=?, available=1,camera=?,width=?,height=?,orientation=?,taken=?,size=?,modified=? WHERE id=?`, item.revision, item.problem, item.meta.Camera, w, h, item.meta.Orientation, nullableStamp(item.meta.TakenAt), item.size, item.modified, id)
		}
		return false, !available || problem != item.problem || revision != item.revision, err
	}
	if id != 0 {
		if _, err = tx.ExecContext(ctx, "UPDATE catalog_photos SET available=0,current=0 WHERE id=?", id); err != nil {
			return false, false, err
		}
	}
	var previousID int64
	err = tx.QueryRowContext(ctx, "SELECT id FROM catalog_photos WHERE path=? AND revision=? AND revision<>'' ORDER BY id DESC LIMIT 1", item.path, item.revision).Scan(&previousID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, false, err
	}
	if previousID != 0 {
		_, err = tx.ExecContext(ctx, "UPDATE catalog_photos SET available=1,current=1,problem=?,size=?,modified=? WHERE id=?", item.problem, item.size, item.modified, previousID)
		return false, true, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO catalog_photos (dir,name,path,format,revision,camera,problem,width,height,orientation,taken,size,modified,available) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, dir, item.name, item.path, item.format, item.revision, item.meta.Camera, item.problem, w, h, item.meta.Orientation, nullableStamp(item.meta.TakenAt), item.size, item.modified, item.revision != "")
	return true, false, err
}

func (c *Catalog) Verify(ctx context.Context, id int64, revision string) (Photo, error) {
	return c.withVerifiedSource(ctx, id, revision, nil)
}

func (c *Catalog) VerifiedUploadJPEG(ctx context.Context, id int64, revision string, maxEdge int) ([]byte, error) {
	var encoded []byte
	_, err := c.withVerifiedSource(ctx, id, revision, func(file *os.File, name string) error {
		var err error
		encoded, err = media.UploadJPEGFile(ctx, file, name, maxEdge)
		return err
	})
	if err != nil {
		return nil, err
	}
	return encoded, nil
}

func (c *Catalog) withVerifiedSource(ctx context.Context, id int64, revision string, read func(*os.File, string) error) (Photo, error) {
	p, err := c.Get(ctx, id)
	if err != nil {
		return p, err
	}
	if p.Revision != revision || revision == "" {
		return p, ErrSourceChanged
	}
	if p.Removed {
		return p, ErrSourceUnavailable
	}
	unavailable := func(cause error) (Photo, error) {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		if p.Available {
			if _, err := c.db.ExecContext(ctx, "UPDATE catalog_photos SET available=0 WHERE id=? AND path=? AND revision=? AND current=1", id, p.Path, revision); err != nil {
				return p, err
			}
			p.Available = false
		}
		return p, cause
	}
	root, err := os.OpenRoot(filepath.Dir(p.Path))
	if err != nil {
		return unavailable(ErrSourceUnavailable)
	}
	defer root.Close()
	file, stat, err := openRegular(root, p.Name)
	if err != nil {
		if errors.Is(err, ErrSourceChanged) {
			return unavailable(ErrSourceChanged)
		}
		return unavailable(ErrSourceUnavailable)
	}
	defer file.Close()
	verify := func() error {
		digest, err := contentRevision(ctx, file)
		if err != nil {
			return err
		}
		if digest != revision || !unchanged(root, p.Name, stat) {
			return ErrSourceChanged
		}
		return nil
	}
	if err = verify(); err != nil {
		if errors.Is(err, ErrSourceChanged) {
			return unavailable(err)
		}
		return p, err
	}
	if read != nil {
		if err = read(file, p.Name); err != nil {
			return p, err
		}
		if err = verify(); err != nil {
			if errors.Is(err, ErrSourceChanged) {
				return unavailable(err)
			}
			return p, err
		}
	}
	current, err := c.Get(ctx, id)
	if err != nil {
		return p, err
	}
	if p.Path != current.Path || p.Revision != current.Revision {
		return p, ErrSourceChanged
	}
	if current.Removed {
		return current, ErrSourceUnavailable
	}
	if !current.Available {
		result, err := c.db.ExecContext(ctx, "UPDATE catalog_photos SET available=1 WHERE id=? AND path=? AND revision=? AND removed=0 AND current=1", id, p.Path, revision)
		if err != nil {
			return current, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return current, err
		}
		if n != 1 {
			return current, ErrSourceUnavailable
		}
		current.Available = true
	}
	return current, nil
}

func (c *Catalog) Relocate(ctx context.Context, id int64, path string) (Photo, error) {
	p, err := c.Get(ctx, id)
	if err != nil {
		return p, err
	}
	dir, err := folder(filepath.Dir(path))
	if err != nil {
		return p, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return p, err
	}
	defer root.Close()
	name := filepath.Base(path)
	if format := photoFormat(name); format == "" || format != p.Format {
		return p, ErrSourceChanged
	}
	item, err := sourceInfo(ctx, root, dir, name, p.Format)
	if err != nil {
		return p, err
	}
	if item.revision == "" || item.revision != p.Revision {
		return p, ErrSourceChanged
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	var occupied bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM catalog_photos WHERE path=? AND current=1 AND id<>?)", item.path, id).Scan(&occupied); err != nil {
		return p, err
	}
	if occupied {
		return p, ErrLocationInUse
	}
	result, err := tx.ExecContext(ctx, "UPDATE catalog_photos SET dir=?,name=?,path=?,available=1,current=1,size=?,modified=?,problem=? WHERE id=? AND path=? AND revision=?",
		dir, name, item.path, item.size, item.modified, item.problem, id, p.Path, p.Revision)
	if err != nil {
		return p, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return p, err
	}
	if n != 1 {
		return p, ErrSourceChanged
	}
	if err = tx.Commit(); err != nil {
		return p, err
	}
	return c.Get(ctx, id)
}
