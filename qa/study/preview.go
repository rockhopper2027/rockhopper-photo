package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"autophoto/internal/adapters/media"
)

func thumbnails(folder, output string) error {
	files, e := os.ReadDir(folder)
	if e != nil {
		return e
	}
	if e = os.Mkdir(output, 0700); e != nil {
		return e
	}
	for k, f := range files {
		if !f.Type().IsRegular() || !strings.EqualFold(filepath.Ext(f.Name()), ".arw") {
			continue
		}
		b, e := media.UploadJPEG(context.Background(), filepath.Join(folder, f.Name()), 230)
		if e != nil {
			return e
		}
		if e = os.WriteFile(filepath.Join(output, fmt.Sprintf("%02d.jpg", k+1)), b, 0600); e != nil {
			return e
		}
	}
	return nil
}
