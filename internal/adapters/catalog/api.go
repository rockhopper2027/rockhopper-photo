package catalog

import (
	"database/sql"
	"time"
)

type Catalog struct {
	db         *sql.DB
	importGate chan struct{}
}

type Photo struct {
	ID                                          int64
	Path, Name, Format, Revision, Camera, Error string
	Width, Height, Orientation                  int
	TakenAt                                     time.Time
	Available, Removed, Exported                bool
	Stars                                       int
	Flag, EditStatus                            string
	Tags                                        []string
}

type Query struct {
	Filename                                                             string
	IDs                                                                  []int64
	Terms                                                                []string
	Text, Format, Camera, Flag, EditStatus, Orientation, Sort, Directory string
	AlbumID                                                              int64
	Tag                                                                  string
	Since, Until                                                         time.Time
	MinStars                                                             int
	Exported, Available                                                  *bool
	Limit, Offset                                                        int
	RecursiveDirectory, MergePairs                                       bool
	// IncludeNames also searches the literal text in filenames. Only a local
	// search box opts in. A filename is never evidence for a visual request.
	IncludeNames bool
	Supplement   Evidence `json:"-"`
	MatchesOnly  bool     // Restrict Search hits without changing its scope-wide evidence counts.
}

type Evidence string

const (
	Match        Evidence = "match"
	NoMatch      Evidence = "no_match"
	Insufficient Evidence = "insufficient"
	Unrecognized Evidence = "unrecognized"
	Failed       Evidence = "failed"
)

type Hit struct {
	Photo    Photo
	Evidence Evidence
	Basis    string
}

type SearchResult struct {
	Hits   []Hit
	Counts map[Evidence]int
}

type Change struct {
	Stars               *int
	Flag, EditStatus    *string
	Exported, Removed   *bool
	AddTags, RemoveTags []string
	AlbumID             int64
	RemoveFromAlbum     bool
}

type Recognition struct {
	PhotoID                                                              int64
	Revision, Connection, Model, Requirement, PromptVersion, RuleVersion string
	Description, Error                                                   string
	Tags, Uncertain                                                      []string
	Evidence                                                             map[string]Evidence
	CreatedAt                                                            time.Time
}

type ImportResult struct{ Added, Updated, Missing, Damaged, Duplicates int }
