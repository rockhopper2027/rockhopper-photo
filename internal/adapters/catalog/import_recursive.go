package catalog

import (
	"context"
	"io/fs"
	"path/filepath"
)

// ImportRecursive imports each accessible directory separately. Symlinked directories
// are not followed; incomplete walks never mark unseen folders as missing.
func (c *Catalog) ImportRecursive(ctx context.Context, root string, progress func(ImportResult)) (ImportResult, error) {
	var total ImportResult
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		r, err := c.Import(ctx, path, func(part ImportResult) {
			if progress != nil {
				p := total
				addImport(&p, part)
				progress(p)
			}
		})
		addImport(&total, r)
		return err
	})
	return total, err
}
func addImport(a *ImportResult, b ImportResult) {
	a.Added += b.Added
	a.Updated += b.Updated
	a.Missing += b.Missing
	a.Damaged += b.Damaged
	a.Duplicates += b.Duplicates
}
