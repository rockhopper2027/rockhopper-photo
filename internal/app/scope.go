package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	cat "autophoto/internal/adapters/catalog"
	"autophoto/internal/domain"
)

// Quoted names can include whitespace, full-width punctuation and Chinese.
// Unresolved explicit references stop dispatch before any text leaves the app.
var (
	quotedFile    = regexp.MustCompile(`(?i)[「“"]([^」”"\r\n/\\]+[.](?:arw|dng|jpe?g))[」”"]`)
	filename      = regexp.MustCompile(`(?i)[a-z0-9_][-a-z0-9_.]*[.](?:arw|dng|jpe?g)\b`)
	fileExtension = regexp.MustCompile(`(?i)[.](?:arw|dng|jpe?g)\b`)
	albumName     = regexp.MustCompile(`相册\s*[「“"]([^」”"\r\n]+)[」”"]`)
)

func (w *Workspace) NamedScope(ctx context.Context, text string) ([]domain.Ref, string, bool, error) {
	q := cat.Query{Limit: -1}
	if strings.Contains(text, "相册") {
		names, err := w.Library.ListAlbums(ctx)
		if err != nil {
			return nil, text, true, err
		}
		if m := albumName.FindAllStringSubmatch(text, -1); len(m) > 0 {
			if len(m) != 1 {
				return nil, text, true, errors.New("提及多个相册，请先打开其中一个")
			}
			for id, name := range names {
				if name == m[0][1] {
					if q.AlbumID != 0 {
						return nil, text, true, errors.New("同名相册不止一个，请从左侧选择")
					}
					q.AlbumID = id
				}
			}
			if q.AlbumID == 0 {
				if strings.Contains(text, "新建") || strings.Contains(text, "创建") || strings.Contains(text, "保存为") {
					return nil, text, false, nil
				}
				return nil, text, true, errors.New("未找到这个相册，请从左侧选择")
			}
			text = strings.ReplaceAll(text, m[0][0], "指定相册")
		} else {
			for id, name := range names {
				if strings.Contains(text+" ", "相册 "+name+" ") {
					if q.AlbumID != 0 {
						return nil, text, true, errors.New("提及多个相册，请先打开其中一个")
					}
					q.AlbumID = id
				}
			}
			if q.AlbumID != 0 {
				text = strings.ReplaceAll(text, "相册 "+names[q.AlbumID], "指定相册")
			}
		}
	}
	var files []string
	text = quotedFile.ReplaceAllStringFunc(text, func(m string) string {
		files = append(files, quotedFile.FindStringSubmatch(m)[1])
		return "指定照片"
	})
	text = filename.ReplaceAllStringFunc(text, func(m string) string { files = append(files, m); return "指定照片" })
	if fileExtension.MatchString(text) {
		return nil, text, true, errors.New("请给中文或含空格的完整文件名加引号，例如「山间 日出.ARW」")
	}
	if len(files) == 0 && q.AlbumID == 0 {
		return nil, text, false, nil
	}
	if len(files) == 0 {
		ps, e := w.Library.List(ctx, q)
		return w.Refs(ps), text, true, e
	}
	var photos []cat.Photo
	seen := map[int64]bool{}
	for _, file := range files {
		q.Filename = file
		ps, e := w.Library.List(ctx, q)
		if e != nil {
			return nil, text, true, e
		}
		var exact []cat.Photo
		for _, p := range ps {
			if strings.EqualFold(p.Name, file) {
				exact = append(exact, p)
			}
		}
		if len(exact) != 1 {
			return nil, text, true, fmt.Errorf("找到 %d 张同名照片，请在图库中指定唯一范围", len(exact))
		}
		if !seen[exact[0].ID] {
			photos = append(photos, exact[0])
			seen[exact[0].ID] = true
		}
	}
	return w.Refs(photos), text, true, nil
}
