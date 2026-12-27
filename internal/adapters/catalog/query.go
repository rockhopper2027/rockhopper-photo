package catalog

import (
	"autophoto/internal/adapters/media"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

func normalized(label string) string {
	return strings.ToLower(strings.Join(strings.Fields(norm.NFKC.String(label)), " "))
}

func canonicalLabel(label string) string {
	label = normalized(label)
	switch label {
	case "没有人", "无人物", "no people", "without people":
		return "无人"
	case "有人", "有 人", "people":
		return "人"
	default:
		return label
	}
}

func filter(q Query) (string, []any, string, error) {
	where := []string{"p.removed=0"}
	var args []any
	if q.MergePairs && q.Format == "" {
		where = append(where, `NOT (p.format='JPEG' AND EXISTS (SELECT 1 FROM catalog_photos raw WHERE raw.dir=p.dir AND raw.current=1 AND raw.removed=0 AND raw.available=1 AND raw.problem='' AND raw.format<>'JPEG' AND lower(substr(raw.name,1,length(raw.name)-length(raw.format)-1))=lower(substr(p.name,1,length(p.name)-CASE WHEN lower(substr(p.name,-5))='.jpeg' THEN 5 ELSE 4 END))))`)
	}
	add := func(predicate string, value any) { where = append(where, predicate); args = append(args, value) }
	switch strings.ToUpper(q.Format) {
	case "":
	case "JPG", "JPEG":
		add("p.format=?", "JPEG")
	default:
		if !media.IsRAW("image." + strings.ToLower(q.Format)) {
			return "", nil, "", errors.New("unsupported image format")
		}
		add("p.format=?", strings.ToUpper(q.Format))
	}
	if q.Directory != "" {
		dir, err := folder(q.Directory)
		if err != nil {
			return "", nil, "", err
		}
		if q.RecursiveDirectory {
			where = append(where, "(p.dir=? OR substr(p.dir,1,length(?))=?)")
			prefix := dir + string(filepath.Separator)
			args = append(args, dir, prefix, prefix)
		} else {
			add("p.dir=?", dir)
		}
	}
	if q.Filename != "" {
		add("instr(lower(p.name),lower(?))>0", q.Filename)
	}
	if q.Camera != "" {
		add("p.camera=?", q.Camera)
	}
	if q.Flag != "" {
		add("p.flag=?", q.Flag)
	}
	if q.EditStatus != "" {
		add("p.edit_status=?", q.EditStatus)
	}
	if q.AlbumID != 0 {
		add("p.id IN (SELECT photo FROM catalog_album_items WHERE album=?)", q.AlbumID)
	}
	if q.Tag != "" {
		add("p.id IN (SELECT photo FROM catalog_tags WHERE label=?)", canonicalLabel(q.Tag))
	}
	if !q.Since.IsZero() {
		add("p.taken>=?", q.Since.UnixNano())
	}
	if !q.Until.IsZero() {
		add("p.taken<?", q.Until.UnixNano())
	}
	if q.MinStars < 0 || q.MinStars > 5 {
		return "", nil, "", errors.New("star filter must be between 0 and 5")
	}
	if q.MinStars > 0 {
		add("p.stars>=?", q.MinStars)
	}
	if q.Exported != nil {
		add("p.exported=?", *q.Exported)
	}
	if q.Available != nil {
		add("p.available=?", *q.Available)
	}
	switch q.Orientation {
	case "":
	case "landscape":
		where = append(where, "p.width>p.height AND p.height>0")
	case "portrait":
		where = append(where, "p.height>p.width AND p.width>0")
	case "square":
		where = append(where, "p.width=p.height AND p.width>0")
	default:
		return "", nil, "", errors.New("unsupported orientation")
	}
	var sort string
	switch q.Sort {
	case "", "taken_desc":
		sort = "p.taken DESC, p.id"
	case "taken":
		sort = "p.taken ASC NULLS LAST, p.id"
	case "name":
		sort = "p.name COLLATE NOCASE, p.id"
	case "name_desc":
		sort = "p.name COLLATE NOCASE DESC, p.id"
	case "stars":
		sort = "p.stars, p.id"
	case "stars_desc":
		sort = "p.stars DESC, p.id"
	case "camera":
		sort = "p.camera COLLATE NOCASE, p.id"
	case "format":
		sort = "p.format, p.id"
	default:
		return "", nil, "", errors.New("unsupported sort")
	}
	return strings.Join(where, " AND "), args, sort, nil
}

// Treat the input as an ordered, deduplicated snapshot. A non-nil empty
// selection joins no photos, while a nil selection leaves scope unrestricted.
func snapshotJoin(ids []int64) (string, []any) {
	if ids == nil {
		return "", nil
	}
	return " JOIN (SELECT value AS id,min(key) AS position FROM json_each(?) GROUP BY value) snap ON snap.id=p.id ", []any{jsonValue(ids)}
}

const latestJoin = " LEFT JOIN catalog_latest lr ON lr.photo=p.id LEFT JOIN catalog_recognition r ON r.id=lr.recognition AND r.revision=p.revision "

func criteria(q Query) ([]string, error) {
	seen := map[string]bool{}
	var terms []string
	for _, raw := range append([]string{q.Text}, q.Terms...) {
		term := canonicalLabel(raw)
		if utf8.RuneCountInString(term) > 200 {
			return nil, errors.New("search term exceeds 200 characters")
		}
		if term != "" && !seen[term] {
			seen[term] = true
			terms = append(terms, term)
		}
	}
	if len(terms) > 8 {
		return nil, errors.New("at most eight search terms are supported")
	}
	return terms, nil
}

func baseQuery(q Query) (string, []any, string, error) {
	where, args, order, err := filter(q)
	if err != nil {
		return "", nil, "", err
	}
	join, ids := snapshotJoin(q.IDs)
	return " FROM catalog_photos p " + join + latestJoin + " WHERE " + where, append(ids, args...), order, nil
}

func contentSQL(terms []string) (string, []any) {
	if len(terms) == 0 {
		return "'match'", nil
	}
	var matches, nonmatches []string
	var args []any
	for _, term := range terms {
		n := len(args) + 1
		arg := fmt.Sprintf("?%d", n)
		args = append(args, term)
		tag := fmt.Sprintf("EXISTS (SELECT 1 FROM catalog_tags t WHERE t.photo=p.id AND t.label=%s", arg)
		veto := fmt.Sprintf("EXISTS (SELECT 1 FROM json_each(p.vetoes) v WHERE v.value=%s)", arg)
		evidence := fmt.Sprintf("(SELECT value FROM json_each(r.evidence) WHERE key=%s)", arg)
		var descriptor string
		if term != "人" && term != "无人" && utf8.RuneCountInString(term) >= 3 {
			descriptor = fmt.Sprintf("r.id IN (SELECT rowid FROM catalog_descriptions WHERE catalog_descriptions MATCH ?%d)", len(args)+1)
			args = append(args, `"`+strings.ReplaceAll(term, `"`, `""`)+`"`)
		} else if term != "人" && term != "无人" {
			descriptor = fmt.Sprintf("instr(lower(r.description),%s)>0", arg)
		} else {
			descriptor = "0"
		}
		manual := tag + " AND source=0)"
		excluded := veto + " OR " + evidence + "='no_match'"
		switch term {
		case "人":
			excluded += " OR EXISTS (SELECT 1 FROM catalog_tags t WHERE t.photo=p.id AND t.label='无人' AND t.source=0)"
		case "无人":
			excluded += " OR EXISTS (SELECT 1 FROM catalog_tags t WHERE t.photo=p.id AND t.label='人' AND t.source=0)"
		}
		nonmatches = append(nonmatches, "(NOT "+manual+" AND ("+excluded+"))")
		matches = append(matches, "("+tag+") OR (NOT "+veto+" AND (COALESCE("+evidence+",'')='match' OR COALESCE("+descriptor+",0))))")
	}
	all := strings.Join(matches, " AND ")
	no := strings.Join(nonmatches, " OR ")
	return "CASE WHEN " + no + " THEN 'no_match' WHEN " + all + " THEN 'match' WHEN r.id IS NULL THEN 'unrecognized' WHEN r.problem<>'' THEN 'failed' ELSE 'insufficient' END", args
}

// SQLite parameters for content are numbered, with structural parameters following
// the SELECT expressions. A second SELECT handles pagination and stable ordering.
func searchSQL(q Query) (string, []any, string, error) {
	where, args, order, err := filter(q)
	if err != nil {
		return "", nil, "", err
	}
	terms, err := criteria(q)
	if err != nil {
		return "", nil, "", err
	}
	content, values := contentSQL(terms)
	join, ids := snapshotJoin(q.IDs)
	position := ""
	if q.IDs != nil && q.Sort == "" {
		position = ",snap.position"
		order = "scoped.position"
	}
	if q.IncludeNames && len(terms) > 0 {
		// Use the original spelling, before mapping labels such as "people"
		// to their canonical meaning. instr treats % and _ as literals.
		name := strings.TrimSpace(strings.Join(append([]string{q.Text}, q.Terms...), " "))
		values = append(values, name)
		arg := fmt.Sprintf("lower(?%d)", len(values))
		at := "instr(lower(p.name)," + arg + ")"
		content = "CASE WHEN " + at + ">0 THEN 'match' ELSE " + content + " END"
		position += ", CASE WHEN lower(p.name)=" + arg + " THEN 0 WHEN " + at + "=1 THEN 1 WHEN " + at + ">0 THEN 2 ELSE 3 END AS name_priority"
		if q.IDs == nil && q.Sort == "" {
			order = "scoped.name_priority," + order
		}
	}
	return "(SELECT p.id AS photo_id," + content + " AS outcome" + position + " FROM catalog_photos p " + join + latestJoin +
		" WHERE " + where + ")", append(append(values, ids...), args...), order, nil
}

func page(q Query) (int, int, error) {
	if q.Offset < 0 {
		return 0, 0, errors.New("negative page offset")
	}
	limit := q.Limit
	if limit == 0 {
		limit = 100
	}
	return limit, q.Offset, nil
}

func (c *Catalog) List(ctx context.Context, q Query) ([]Photo, error) {
	limit, offset, err := page(q)
	if err != nil {
		return nil, err
	}
	terms, err := criteria(q)
	if err != nil {
		return nil, err
	}
	var query string
	var args []any
	if len(terms) > 0 {
		classified, values, order, err := searchSQL(q)
		if err != nil {
			return nil, err
		}
		query = "WITH scoped AS " + classified + " SELECT " + photoColumns + " FROM scoped JOIN catalog_photos p ON p.id=scoped.photo_id WHERE scoped.outcome='match' ORDER BY " + order
		args = values
	} else {
		where, values, order, err := filter(q)
		if err != nil {
			return nil, err
		}
		join, ids := snapshotJoin(q.IDs)
		if q.IDs != nil && q.Sort == "" {
			order = "snap.position"
		}
		query = "SELECT " + photoColumns + " FROM catalog_photos p " + join + " WHERE " + where + " ORDER BY " + order
		args = append(ids, values...)
	}
	rows, err := c.db.QueryContext(ctx, query+" LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Photo{}
	for rows.Next() {
		p, err := scanPhoto(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (c *Catalog) Search(ctx context.Context, q Query) (SearchResult, error) {
	result := SearchResult{Hits: []Hit{}, Counts: map[Evidence]int{}}
	limit, offset, err := page(q)
	if err != nil {
		return result, err
	}
	classified, args, order, err := searchSQL(q)
	if err != nil {
		return result, err
	}
	terms, err := criteria(q)
	if err != nil {
		return result, err
	}
	// The materialized outcomes serve both the full counts and the page.
	// Construct basis labels only for the page to avoid re-running FTS or
	// scanning descriptions for records that the caller will not display.
	basis := "'local fields'"
	if len(terms) > 0 {
		basis = `CASE scoped.outcome
		WHEN 'match' THEN CASE WHEN (
			SELECT count(*) FROM catalog_tags
			WHERE photo=p.id AND source=0 AND label IN (SELECT value FROM json_each(?))
		)=? THEN 'manual tags' ELSE 'model description, tags or evidence' END
		WHEN 'no_match' THEN 'explicit exclusion'
		WHEN 'unrecognized' THEN 'unrecognized'
		WHEN 'failed' THEN 'recognition failed'
		ELSE 'insufficient evidence' END`
		args = append(args, jsonValue(terms), len(terms))
		if q.IncludeNames {
			basis = "CASE WHEN scoped.name_priority<3 THEN 'filename' ELSE " + basis + " END"
		}
	}
	if q.IDs == nil || q.Sort != "" {
		order = "(scoped.outcome<>'match')," + order
	}
	matchFilter := ""
	if q.Supplement != "" {
		if q.MatchesOnly || (q.Supplement != Insufficient && q.Supplement != Failed && q.Supplement != Unrecognized) {
			return result, errors.New("invalid supplemental search")
		}
		matchFilter = " WHERE scoped.outcome=?"
		args = append(args, q.Supplement)
	} else if q.MatchesOnly {
		matchFilter = " WHERE scoped.outcome='match'"
	}
	query := "WITH scoped AS MATERIALIZED " + classified +
		" SELECT outcome,count(*),0,'','','','','','',0,0,0,NULL,0,0,0,0,'','','[]','' FROM scoped GROUP BY outcome" +
		" UNION ALL SELECT * FROM (SELECT scoped.outcome,0," + photoColumns + "," + basis +
		" FROM scoped JOIN catalog_photos p ON p.id=scoped.photo_id" + matchFilter + " ORDER BY " + order + " LIMIT ? OFFSET ?)"
	rows, err := c.db.QueryContext(ctx, query, append(args, limit, offset)...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var hit Hit
		var n int
		hit.Photo, err = scanSearchRow(rows, &hit, &n)
		if err != nil {
			return result, err
		}
		if n > 0 {
			result.Counts[hit.Evidence] = n
		} else {
			result.Hits = append(result.Hits, hit)
		}
	}
	return result, rows.Err()
}

func scanSearchRow(row scanner, hit *Hit, n *int) (Photo, error) {
	return scanPhotoColumns(row, []any{&hit.Evidence, n}, []any{&hit.Basis})
}

func (c *Catalog) Count(ctx context.Context, q Query) (total, recognized int, err error) {
	base, args, _, err := baseQuery(q)
	if err != nil {
		return 0, 0, err
	}
	err = c.db.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(r.id IS NOT NULL AND r.problem=''),0)"+base, args...).Scan(&total, &recognized)
	return
}
