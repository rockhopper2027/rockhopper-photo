package catalog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ImportFiles indexes just the chosen regular files. Unlike refreshing a
// directory this does not enumerate siblings or mark any other photo missing.
// Inspect outside the write transaction so an external drive can't block reads.
func (c *Catalog) ImportFiles(ctx context.Context, paths []string) (ids []int64, skipped int, err error) {
	select {
	case c.importGate <- struct{}{}:
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}
	defer func() { <-c.importGate }()
	seen := make(map[string]bool, len(paths))
	items := make([]imported, 0, len(paths))
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, skipped, err
		}
		name := filepath.Base(path)
		format := photoFormat(name)
		if format == "" {
			skipped++
			continue
		}
		dir, err := folder(filepath.Dir(path))
		if err != nil {
			skipped++
			continue
		}
		canonical := filepath.Join(dir, name)
		if seen[canonical] {
			continue
		}
		seen[canonical] = true
		root, err := os.OpenRoot(dir)
		if err != nil {
			skipped++
			continue
		}
		item, err := sourceInfo(ctx, root, dir, name, format)
		root.Close()
		if err != nil {
			if ctx.Err() != nil {
				return nil, skipped, ctx.Err()
			}
			skipped++
			continue
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil, skipped, errors.New("未找到可读取的照片，请选择 ARW、DNG 或 JPEG 文件")
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, skipped, err
	}
	defer tx.Rollback()
	for _, item := range items {
		if _, _, err := saveImported(ctx, tx, filepath.Dir(item.path), item); err != nil {
			return nil, skipped, err
		}
		// An explicit re-open restores a previously hidden photo, retaining
		// its tags and rating. A different revision gets its own record.
		var id int64
		if err := tx.QueryRowContext(ctx, "UPDATE catalog_photos SET removed=0 WHERE path=? AND current=1 AND revision=? RETURNING id", item.path, item.revision).Scan(&id); err != nil {
			return nil, skipped, fmt.Errorf("无法加入 %s：%w", item.name, err)
		}
		ids = append(ids, id)
	}
	if err := tx.Commit(); err != nil {
		return nil, skipped, err
	}
	return ids, skipped, nil
}
