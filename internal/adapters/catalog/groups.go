package catalog

import (
	"context"
	"path/filepath"
	"time"
)

type OrganizationGroup struct {
	Label string
	Count int
	Query Query
}

// Capture times are bucketed in local time, just like the date picker.
// Within one folder a two-hour break starts a new shooting event.
func (c *Catalog) OrganizationGroups(ctx context.Context) (dates, events []OrganizationGroup, err error) {
	rows, err := c.db.QueryContext(ctx, `SELECT dir,taken FROM catalog_photos WHERE removed=0 AND current=1 AND taken IS NOT NULL ORDER BY taken DESC,id DESC`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	last := map[string]int{}
	for rows.Next() {
		var dir string
		var stamp int64
		if err = rows.Scan(&dir, &stamp); err != nil {
			return nil, nil, err
		}
		at := time.Unix(0, stamp).Local()
		day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, at.Location())
		if len(dates) == 0 || !dates[len(dates)-1].Query.Since.Equal(day) {
			if len(dates) >= 24 && len(events) >= 24 && at.Before(events[23].Query.Since.Add(-2*time.Hour)) {
				break
			}
			if len(dates) < 24 {
				dates = append(dates, OrganizationGroup{Label: day.Format(time.DateOnly), Query: Query{Since: day, Until: day.AddDate(0, 0, 1)}})
			}
		}
		if dates[len(dates)-1].Query.Since.Equal(day) {
			dates[len(dates)-1].Count++
		}
		index, ok := last[dir]
		if !ok || events[index].Query.Since.Sub(at) > 2*time.Hour {
			if len(events) >= 24 {
				continue
			}
			index = len(events)
			last[dir] = index
			events = append(events, OrganizationGroup{Query: Query{Directory: dir, Until: at.Add(time.Nanosecond)}})
		}
		e := &events[index]
		e.Query.Since = at
		e.Count++
		e.Label = at.Format("01-02 15:04") + " · " + filepath.Base(dir)
	}
	return dates, events, rows.Err()
}
