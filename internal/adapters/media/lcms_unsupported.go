//go:build !linux || (!amd64 && !arm64)

package media

func loadCMS() *cmsAPI { return nil }
