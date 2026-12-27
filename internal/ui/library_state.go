package ui

import (
	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/media"
	"autophoto/internal/domain"
	"time"
)

type libraryState struct {
	rosterFinal, undoRoster bool
	openedFiles             bool
	rosterRefs              map[int64]domain.Ref
	noteJob                 int64
	noteDraft               string
	showNote                bool
	recursive               bool
	rosterLabels            map[int64]string
	rosterID                int64
	rosterTitle             string
	filterError             string
	searchAt                time.Time
	searchFocused           bool
	smartID                 int64
	mergePairs              bool
	extraKind               cat.Evidence
	extraOffset             int
	thumbSize               string
	smartName               string
	smartAlbums             []cat.SmartAlbum
	smartLoaded             bool
	groupGeneration         int
	groupsLoaded            bool
	dates, events           []cat.OrganizationGroup
	extraHits               []cat.Hit
	extraLoading            bool
	extraGeneration         int
	infoID                  int64
	infoRevision            string
	info                    media.CameraInfo
	infoStatus              string
}
