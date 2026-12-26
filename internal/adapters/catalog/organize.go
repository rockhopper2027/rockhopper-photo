package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

type undoEntry struct {
	CreatedAlbum               int64
	ID, Album                  int64
	Stars                      *int
	Flag, EditStatus           *string
	Exported, Removed, InAlbum *bool
	Tags, Vetoes               *string
}

func normalizeLabels(labels []string) []string {
	values := map[string]bool{}
	for _, label := range labels {
		label = canonicalLabel(label)
		if label != "" {
			values[label] = true
		}
	}
	return orderedLabels(values)
}

func orderedLabels(labels map[string]bool) []string {
	out := make([]string, 0, len(labels))
	for label := range labels {
		out = append(out, label)
	}
	sort.Strings(out)
	return out
}

func updateLabels(ctx context.Context, tx *sql.Tx, id int64, tags, vetoes string) error {
	if _, err := tx.ExecContext(ctx, "UPDATE catalog_photos SET tags=?,vetoes=? WHERE id=?", tags, vetoes, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM catalog_tags WHERE photo=? AND source=0", id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO catalog_tags(photo,label,source) SELECT ?,value,0 FROM json_each(?)", id, tags); err != nil {
		return err
	}
	return refreshRecognition(ctx, tx, id, false)
}

func applyLabels(initial, rejected string, adds, removes []string) (string, string, error) {
	var old, vetoes []string
	if err := json.Unmarshal([]byte(initial), &old); err != nil {
		return "", "", err
	}
	if err := json.Unmarshal([]byte(rejected), &vetoes); err != nil {
		return "", "", err
	}
	tagSet := map[string]bool{}
	vetoSet := map[string]bool{}
	for _, label := range old {
		tagSet[label] = true
	}
	for _, label := range vetoes {
		vetoSet[label] = true
	}
	for _, label := range normalizeLabels(removes) {
		delete(tagSet, label)
		vetoSet[label] = true
	}
	for _, label := range normalizeLabels(adds) {
		switch label {
		case "人":
			delete(tagSet, "无人")
		case "无人":
			delete(tagSet, "人")
		}
		tagSet[label] = true
		delete(vetoSet, label)
	}
	return jsonValue(orderedLabels(tagSet)), jsonValue(orderedLabels(vetoSet)), nil
}

func (c *Catalog) Organize(ctx context.Context, ids []int64, change Change) error {
	if len(ids) == 0 {
		return errors.New("select photos to organize")
	}
	if change.Stars != nil && (*change.Stars < 0 || *change.Stars > 5) {
		return errors.New("stars must be between 0 and 5")
	}
	if change.Stars == nil && change.Flag == nil && change.EditStatus == nil && change.Exported == nil && change.Removed == nil && len(change.AddTags) == 0 && len(change.RemoveTags) == 0 && change.AlbumID == 0 {
		return errors.New("no organization change")
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if change.AlbumID != 0 {
		var exists bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM catalog_albums WHERE id=?)", change.AlbumID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return sql.ErrNoRows
		}
	}
	var snapshot []undoEntry
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		var stars int
		var flag, edit, tags, vetoes string
		var exported, removed bool
		if err = tx.QueryRowContext(ctx, "SELECT stars,flag,edit_status,exported,removed,tags,vetoes FROM catalog_photos WHERE id=?", id).Scan(&stars, &flag, &edit, &exported, &removed, &tags, &vetoes); err != nil {
			return err
		}
		entry := undoEntry{ID: id, Album: change.AlbumID}
		if change.Stars != nil {
			entry.Stars = &stars
		}
		if change.Flag != nil {
			entry.Flag = &flag
		}
		if change.EditStatus != nil {
			entry.EditStatus = &edit
		}
		if change.Exported != nil {
			entry.Exported = &exported
		}
		if change.Removed != nil {
			entry.Removed = &removed
		}
		if _, err = tx.ExecContext(ctx, `UPDATE catalog_photos SET stars=coalesce(?,stars),flag=coalesce(?,flag),edit_status=coalesce(?,edit_status),exported=coalesce(?,exported),removed=coalesce(?,removed) WHERE id=?`, change.Stars, change.Flag, change.EditStatus, change.Exported, change.Removed, id); err != nil {
			return err
		}
		if len(change.AddTags) > 0 || len(change.RemoveTags) > 0 {
			entry.Tags, entry.Vetoes = &tags, &vetoes
			newTags, newVetoes, err := applyLabels(tags, vetoes, change.AddTags, change.RemoveTags)
			if err != nil {
				return err
			}
			if err = updateLabels(ctx, tx, id, newTags, newVetoes); err != nil {
				return err
			}
		}
		if change.AlbumID != 0 {
			var included bool
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM catalog_album_items WHERE album=? AND photo=?)", change.AlbumID, id).Scan(&included); err != nil {
				return err
			}
			entry.InAlbum = &included
			if err = setAlbum(ctx, tx, change.AlbumID, id, !change.RemoveFromAlbum); err != nil {
				return err
			}
		}
		snapshot = append(snapshot, entry)
	}
	if err = saveUndo(ctx, tx, snapshot); err != nil {
		return err
	}
	return tx.Commit()
}

// AcceptSuggestions makes each selected photo's pending tags manual decisions.
func (c *Catalog) AcceptSuggestions(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return errors.New("select photos to accept suggestions")
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var snapshot []undoEntry
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		var tags, vetoes, pending string
		err = tx.QueryRowContext(ctx, "SELECT p.tags,p.vetoes,"+pendingTagsSQL+
			" FROM catalog_photos p WHERE p.id=? AND p.removed=0", id).Scan(&tags, &vetoes, &pending)
		if err != nil {
			return err
		}
		var labels []string
		if err = json.Unmarshal([]byte(pending), &labels); err != nil {
			return err
		}
		if len(labels) == 0 {
			continue
		}
		combined, newVetoes, err := applyLabels(tags, vetoes, labels, nil)
		if err != nil {
			return err
		}
		if err = updateLabels(ctx, tx, id, combined, newVetoes); err != nil {
			return err
		}
		snapshot = append(snapshot, undoEntry{ID: id, Tags: &tags, Vetoes: &vetoes})
	}
	if len(snapshot) == 0 {
		return nil
	}
	if err = saveUndo(ctx, tx, snapshot); err != nil {
		return err
	}
	return tx.Commit()
}

func saveUndo(ctx context.Context, tx *sql.Tx, entries []undoEntry) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO catalog_undo(id,snapshot) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET snapshot=excluded.snapshot", jsonValue(entries))
	return err
}

func setAlbum(ctx context.Context, tx *sql.Tx, album, id int64, add bool) error {
	query := "DELETE FROM catalog_album_items WHERE album=? AND photo=?"
	if add {
		query = "INSERT OR IGNORE INTO catalog_album_items(album,photo) VALUES(?,?)"
	}
	_, err := tx.ExecContext(ctx, query, album, id)
	return err
}

func (c *Catalog) Undo(ctx context.Context) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	if err = tx.QueryRowContext(ctx, "SELECT snapshot FROM catalog_undo WHERE id=1").Scan(&raw); err != nil {
		return err
	}
	var snapshot []undoEntry
	if err = json.Unmarshal([]byte(raw), &snapshot); err != nil {
		return err
	}
	for _, entry := range snapshot {
		if entry.CreatedAlbum != 0 {
			if _, err = tx.ExecContext(ctx, "DELETE FROM catalog_album_items WHERE album=?", entry.CreatedAlbum); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM catalog_albums WHERE id=?", entry.CreatedAlbum); err != nil {
				return err
			}
			continue
		}
		if _, err = tx.ExecContext(ctx, `UPDATE catalog_photos SET stars=coalesce(?,stars),flag=coalesce(?,flag),edit_status=coalesce(?,edit_status),exported=coalesce(?,exported),removed=coalesce(?,removed) WHERE id=?`, entry.Stars, entry.Flag, entry.EditStatus, entry.Exported, entry.Removed, entry.ID); err != nil {
			return err
		}
		if entry.Tags != nil {
			if err = updateLabels(ctx, tx, entry.ID, *entry.Tags, *entry.Vetoes); err != nil {
				return err
			}
		}
		if entry.InAlbum != nil {
			if err = setAlbum(ctx, tx, entry.Album, entry.ID, *entry.InAlbum); err != nil {
				return err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM catalog_undo WHERE id=1"); err != nil {
		return err
	}
	return tx.Commit()
}

func (c *Catalog) CreateAlbum(ctx context.Context, name string) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 400 {
		return 0, errors.New("invalid album name")
	}
	r, err := c.db.ExecContext(ctx, "INSERT INTO catalog_albums(name) VALUES(?)", name)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

func (c *Catalog) ListAlbums(ctx context.Context) (map[int64]string, error) {
	rows, err := c.db.QueryContext(ctx, "SELECT id,name FROM catalog_albums ORDER BY name,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	albums := map[int64]string{}
	for rows.Next() {
		var id int64
		var name string
		if err = rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		albums[id] = name
	}
	return albums, rows.Err()
}

func (c *Catalog) SetExported(ctx context.Context, id int64, revision string) error {
	result, err := c.db.ExecContext(ctx, "UPDATE catalog_photos SET exported=1 WHERE id=? AND revision=? AND revision<>''", id, revision)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrSourceChanged
	}
	return nil
}

// CreateCollection commits album creation and membership as a single undoable change.
func (c *Catalog) CreateCollection(ctx context.Context, name string, ids []int64) error {
	if len(ids) == 0 {
		return errors.New("没有照片可保存到相册")
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 400 {
		return errors.New("请输入简短的相册名")
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, "INSERT INTO catalog_albums(name) VALUES(?)", name)
	if err != nil {
		return err
	}
	album, err := r.LastInsertId()
	if err != nil {
		return err
	}
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		r, err = tx.ExecContext(ctx, "INSERT INTO catalog_album_items(album,photo) SELECT ?,id FROM catalog_photos WHERE id=? AND removed=0", album, id)
		if err != nil {
			return err
		}
		if n, e := r.RowsAffected(); e != nil || n != 1 {
			return ErrSourceUnavailable
		}
	}
	snapshot := []undoEntry{{CreatedAlbum: album}}
	if err = saveUndo(ctx, tx, snapshot); err != nil {
		return err
	}
	return tx.Commit()
}
