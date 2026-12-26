package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Design struct {
	Name, Objective string
	Queries, Scenes []string
	PerScene        int
}

var design = Design{
	Name:      "snow",
	Objective: objective,
	Queries:   []string{"雪景", "人物", "夜景"},
	Scenes:    []string{"burst", "portrait", "landscape", "night"},
}

func loadDesign(root string) error {
	var d Design
	e := read(filepath.Join(root, "design.json"), &d)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if d.Name == "" || d.Objective == "" || len(d.Scenes) == 0 || len(d.Queries) == 0 || len(d.Queries) > 8 || d.PerScene < 1 {
		return errors.New("invalid study design")
	}
	for i, name := range d.Scenes {
		if name == "" || slices.Contains(d.Scenes[:i], name) {
			return errors.New("invalid scene names")
		}
	}
	design = d
	return nil
}
func sceneFor(name string) string {
	for _, prefix := range design.Scenes {
		if strings.HasPrefix(name, prefix) {
			return prefix
		}
	}
	return ""
}
func instructions() string {
	if design.Name == "snow" {
		return criteria
	}
	return "只依据可见内容给出 4–6 个简短可核对的中文标签，包含主体、主色和光线，不推断身份、国籍或拍摄地点。另在 evidence 按以下原样键名分别提供 match、no_match 或 insufficient：" + strings.Join(design.Queries, "、") + "。夜景需要明确的夜间环境，日落不能直接算夜景。动物含鸟类、昆虫。人物只要清晰看见人即可。"
}
