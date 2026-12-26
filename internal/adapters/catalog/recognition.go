package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const recognitionColumns = "r.photo,r.revision,r.connection,r.model,r.requirement,r.prompt,r.rules,r.created,r.description,r.tags,r.uncertain,r.evidence,r.problem"

func scanRecognition(row scanner, extra ...any) (Recognition, error) {
	var r Recognition
	var created int64
	var tags, uncertain, evidence string
	fields := []any{&r.PhotoID, &r.Revision, &r.Connection, &r.Model, &r.Requirement, &r.PromptVersion, &r.RuleVersion, &created, &r.Description, &tags, &uncertain, &evidence, &r.Error}
	if err := row.Scan(append(fields, extra...)...); err != nil {
		return r, err
	}
	r.CreatedAt = time.Unix(0, created).UTC()
	for _, value := range []struct {
		encoded string
		output  any
	}{{tags, &r.Tags}, {uncertain, &r.Uncertain}, {evidence, &r.Evidence}} {
		if err := json.Unmarshal([]byte(value.encoded), value.output); err != nil {
			return r, err
		}
	}
	return r, nil
}

const pendingTagsSQL = "(SELECT json_group_array(t.label) FROM catalog_tags t WHERE t.photo=p.id AND t.source=1 AND NOT EXISTS (" +
	"SELECT 1 FROM catalog_tags manual WHERE manual.photo=t.photo AND manual.source=0 AND " +
	"(manual.label=t.label OR (manual.label='人' AND t.label='无人') OR (manual.label='无人' AND t.label='人'))))"

// Latest returns the current recognition and its pending tag suggestions.
func (c *Catalog) Latest(ctx context.Context, id int64) (Recognition, error) {
	var pending string
	r, err := scanRecognition(c.db.QueryRowContext(ctx, "SELECT "+recognitionColumns+
		", "+pendingTagsSQL+
		" FROM catalog_photos p JOIN catalog_latest l ON l.photo=p.id"+
		" JOIN catalog_recognition r ON r.id=l.recognition AND r.revision=p.revision WHERE p.id=?", id), &pending)
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal([]byte(pending), &r.Tags); err != nil {
		return r, err
	}
	slices.Sort(r.Tags)
	return r, nil
}

func keyArgs(r Recognition) []any {
	return []any{r.PhotoID, r.Revision, r.Connection, r.Model, r.Requirement, r.PromptVersion, r.RuleVersion}
}

const recognitionKey = "r.photo=? AND r.revision=? AND r.connection=? AND r.model=? AND r.requirement=? AND r.prompt=? AND r.rules=?"

func (c *Catalog) FindRecognition(ctx context.Context, key Recognition) (Recognition, error) {
	return scanRecognition(c.db.QueryRowContext(ctx, "SELECT "+recognitionColumns+" FROM catalog_recognition r WHERE "+recognitionKey+" AND r.problem=''", keyArgs(key)...))
}

func (c *Catalog) SaveRecognition(ctx context.Context, r Recognition) error {
	if r.PhotoID <= 0 || r.Revision == "" || strings.TrimSpace(r.Model) == "" {
		return errors.New("recognition needs an image revision and a model")
	}
	if utf8.RuneCountInString(r.Description) > 10000 || len(r.Tags) > 128 || len(r.Uncertain) > 128 || len(r.Evidence) > 128 {
		return errors.New("recognition exceeds metadata limits")
	}
	evidence := make(map[string]Evidence, len(r.Evidence))
	for key, value := range r.Evidence {
		key = canonicalLabel(key)
		if key == "" || utf8.RuneCountInString(key) > 200 {
			return errors.New("invalid recognition criterion")
		}
		switch value {
		case Match, NoMatch, Insufficient:
		default:
			return errors.New("invalid recognition evidence")
		}
		if prior, ok := evidence[key]; ok && prior != value {
			return errors.New("conflicting recognition evidence")
		}
		evidence[key] = value
	}
	// Only explicit positive or negative evidence can establish the inverse.
	if _, ok := evidence["无人"]; !ok {
		switch evidence["人"] {
		case Match:
			evidence["无人"] = NoMatch
		case NoMatch:
			evidence["无人"] = Match
		}
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	tags := normalizeLabels(r.Tags)
	if r.Error != "" {
		tags = nil
		evidence = nil
		r.Description = ""
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var revision string
	if err = tx.QueryRowContext(ctx, "SELECT revision FROM catalog_photos WHERE id=?", r.PhotoID).Scan(&revision); err != nil {
		return err
	}
	if revision != r.Revision {
		return ErrSourceChanged
	}
	// A failed retry must not replace a reusable result.
	if _, err = tx.ExecContext(ctx, `INSERT INTO catalog_recognition (photo,revision,connection,model,requirement,prompt,rules,created,description,tags,uncertain,evidence,problem)
	VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(photo,revision,connection,model,requirement,prompt,rules) DO UPDATE SET
	created=excluded.created,description=excluded.description,tags=excluded.tags,uncertain=excluded.uncertain,evidence=excluded.evidence,problem=excluded.problem
	WHERE excluded.created>=catalog_recognition.created AND (excluded.problem='' OR catalog_recognition.problem<>'')`,
		append(keyArgs(r), r.CreatedAt.UnixNano(), strings.TrimSpace(r.Description), jsonValue(tags), jsonValue(r.Uncertain), jsonValue(evidence), r.Error)...); err != nil {
		return err
	}
	var id int64
	if err = tx.QueryRowContext(ctx, `SELECT id FROM catalog_recognition WHERE photo=? AND revision=? ORDER BY created DESC,id DESC LIMIT 1`, r.PhotoID, r.Revision).Scan(&id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO catalog_latest (photo,recognition) VALUES(?,?) ON CONFLICT(photo) DO UPDATE SET recognition=excluded.recognition`, r.PhotoID, id); err != nil {
		return err
	}
	if err = refreshRecognition(ctx, tx, r.PhotoID, true); err != nil {
		return err
	}
	return tx.Commit()
}

func refreshRecognition(ctx context.Context, tx *sql.Tx, id int64, reindexDescription bool) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM catalog_tags WHERE photo=? AND source=1", id); err != nil {
		return err
	}
	// The FTS document rowid is the current recognition ID. Remove documents
	// of earlier versions for this photo, and replace the active document.
	if reindexDescription {
		if _, err := tx.ExecContext(ctx, "DELETE FROM catalog_descriptions WHERE rowid IN (SELECT id FROM catalog_recognition WHERE photo=?)", id); err != nil {
			return err
		}
	}
	var recognitionID int64
	var description, tagsJSON, vetoJSON, manualJSON string
	err := tx.QueryRowContext(ctx, `SELECT r.id,r.description,r.tags,p.vetoes,p.tags FROM catalog_photos p JOIN catalog_latest l ON l.photo=p.id JOIN catalog_recognition r ON r.id=l.recognition WHERE p.id=? AND r.problem=''`, id).Scan(&recognitionID, &description, &tagsJSON, &vetoJSON, &manualJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if reindexDescription {
		if _, err = tx.ExecContext(ctx, "INSERT INTO catalog_descriptions(rowid,description) VALUES(?,?)", recognitionID, normalized(description)); err != nil {
			return err
		}
	}
	var tags, vetoes, manual []string
	if err = json.Unmarshal([]byte(tagsJSON), &tags); err != nil {
		return err
	}
	if err = json.Unmarshal([]byte(vetoJSON), &vetoes); err != nil {
		return err
	}
	if err = json.Unmarshal([]byte(manualJSON), &manual); err != nil {
		return err
	}
	rejected := make(map[string]bool, len(vetoes)+1)
	for _, label := range vetoes {
		rejected[label] = true
	}
	for _, label := range manual {
		switch label {
		case "人":
			rejected["无人"] = true
		case "无人":
			rejected["人"] = true
		}
	}
	for _, label := range tags {
		if rejected[label] {
			continue
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO catalog_tags(photo,label,source) VALUES(?,?,1)", id, label); err != nil {
			return err
		}
	}
	return nil
}

func (c *Catalog) ClearRecognitions(ctx context.Context) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, query := range []string{"DELETE FROM catalog_tags WHERE source=1", "DELETE FROM catalog_latest", "DELETE FROM catalog_descriptions", "DELETE FROM catalog_recognition"} {
		if _, err = tx.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return tx.Commit()
}
