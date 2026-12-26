package ui

import (
	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/adapters/media"
)

type libraryState struct {
	recursive       bool
	extraKind       cat.Evidence
	extraOffset     int
	thumbSize       string
	smartName       string
	smartAlbums     []cat.SmartAlbum
	smartLoaded     bool
	groupGeneration int
	groupsLoaded    bool
	dates, events   []cat.OrganizationGroup
	extraHits       []cat.Hit
	extraLoading    bool
	extraGeneration int
	infoID          int64
	infoRevision    string
	info            media.CameraInfo
	infoStatus      string
}
