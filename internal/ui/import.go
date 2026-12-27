package ui

import (
	"fmt"
	"os"
	"slices"

	cat "autophoto/internal/adapters/catalog"
	"github.com/egoist/mygo"
)

func (a *Desktop) dropPhotos(paths []string) {
	if len(paths) == 1 {
		st, err := os.Stat(paths[0])
		if err == nil && st.IsDir() {
			a.importDir(paths[0])
			return
		}
	}
	a.importFiles(slices.Clone(paths))
}

func (a *Desktop) choosePhotos() {
	a.work(func() error {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title: "打开照片", Parent: a.win, Multiple: true,
			Filters: []mygo.FileFilter{{Name: "照片", Extensions: []string{"arw", "ARW", "dng", "DNG", "jpeg", "JPEG", "jpg", "JPG"}}},
		})
		if err == nil && len(paths) > 0 {
			a.post(func() { a.importFiles(paths) })
		}
		return err
	})
}
func (a *Desktop) importFiles(paths []string) {
	if a.importing || len(paths) == 0 {
		return
	}
	a.importing = true
	a.notice = ""
	page, gen := a.page, a.generation
	a.work(func() error {
		ids, skipped, err := a.w.Library.ImportFiles(a.ctx, paths)
		a.post(func() {
			a.importing = false
			if err != nil {
				a.notice = err.Error()
				return
			}
			a.wizard = false
			if !a.prefs.Guided {
				a.prefs.Guided = true
				if err := a.w.Set(a.prefs); err != nil {
					a.notice = err.Error()
					return
				}
			}
			// A long read must not pull someone out of a different workspace.
			a.groupsLoaded = false
			if a.page == page && a.generation == gen {
				a.browse(cat.Query{IDs: ids})
				a.openedFiles = true
			} else {
				a.reload()
			}
			if skipped > 0 {
				a.notice = fmt.Sprintf("已打开 %d 张，跳过 %d 个无法读取或不支持的项目", len(ids), skipped)
			} else {
				a.flash(fmt.Sprintf("已打开 %d 张照片", len(ids)))
			}
		})
		return nil
	})
}
