package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

type SmartAlbum struct {
	ID    int64
	Name  string
	Query Query
}

func (c *Catalog) SaveSmartAlbum(ctx context.Context, name string, q Query) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 400 {
		return errors.New("请输入简短的智能相册名称")
	}
	q.Offset = 0
	q.Limit = 0
	q.MatchesOnly = false
	if _, _, _, err := filter(q); err != nil {
		return err
	}
	if _, err := criteria(q); err != nil {
		return err
	}
	data, err := json.Marshal(q)
	if err != nil {
		return err
	}
	_, err = c.db.ExecContext(ctx, `INSERT INTO catalog_smart_albums(name,query) VALUES(?,?)`, name, string(data))
	return err
}
func (c *Catalog) ListSmartAlbums(ctx context.Context) ([]SmartAlbum, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT id,name,query FROM catalog_smart_albums ORDER BY name,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []SmartAlbum
	for rows.Next() {
		var a SmartAlbum
		var data string
		if err = rows.Scan(&a.ID, &a.Name, &data); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(data), &a.Query); err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}
func (c *Catalog) DeleteSmartAlbum(ctx context.Context, id int64) error {
	_, err := c.db.ExecContext(ctx, `DELETE FROM catalog_smart_albums WHERE id=?`, id)
	return err
}
