package jobs

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"autophoto/internal/domain"
)

// Selection is separate from the immutable recommendations. Decisions are
// scoped by job; snapshots copied to later edit jobs never follow changes here.
type Selection struct {
	Picks        map[int64]string
	Frames       map[int64]bool
	Requirements string
	History      []Decision
}
type Decision struct {
	At       time.Time
	Photo    int64
	Action   string
	Replaced []int64
	Previous map[int64]string `json:",omitempty"`
}

func (s *Service) Selection(id int64) (Selection, error) {
	var choices Selection
	err := s.Journal.Get("selection", id, &choices)
	if errors.Is(err, sql.ErrNoRows) {
		// Read decisions created before frame protection was part of selection.
		err = s.Journal.Get("picks", id, &choices.Picks)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
	}
	return choices, err
}
func (c Selection) Ref(i Item) domain.Ref {
	r := i.Ref
	if v, ok := c.Picks[i.ID]; ok {
		r.Pick = v
	}
	r.Protect = r.Protect || c.Frames[i.ID] || domain.Protected(c.Requirements)
	return r
}
func (c Selection) Final(j Job) []domain.Ref {
	var list []domain.Ref
	for _, i := range j.Items {
		r := c.Ref(i)
		if r.Pick == "必选" || r.Pick == "" && i.Rank == "首选" {
			list = append(list, r)
		}
	}
	return list
}
func (c Selection) Prompt(prompt string) string {
	if c.Requirements == "" {
		return prompt
	}
	if strings.TrimSpace(prompt) == "" {
		prompt = "自然通透，保留照片真实质感"
	}
	return prompt + "。保留与复审要求：" + c.Requirements
}
func (s *Service) Decide(id, photo int64, action, requirements string) (Selection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.Get(id)
	if err != nil {
		return Selection{}, err
	}
	if j.Kind != Select || j.State != Done {
		return Selection{}, errors.New("只可修改选片完成后的名单")
	}
	idx := slices.IndexFunc(j.Items, func(i Item) bool { return i.ID == photo })
	if idx < 0 {
		return Selection{}, errors.New("照片不在本次选片范围")
	}
	c, err := s.Selection(id)
	if err != nil {
		return Selection{}, err
	}
	if c.Picks == nil {
		c.Picks = map[int64]string{}
	}
	if c.Frames == nil {
		c.Frames = map[int64]bool{}
	}
	d := Decision{At: time.Now(), Photo: photo, Action: action}
	item := j.Items[idx]
	if action == "必选" || action == "排除" || action == "恢复推荐" || action == "替换本组首选" {
		d.Previous = map[int64]string{photo: c.Picks[photo]}
	}
	switch action {
	case "撤销选片":
		if len(c.History) == 0 || c.History[len(c.History)-1].Previous == nil {
			return Selection{}, errors.New("没有可撤销的选片决定")
		}
		last := c.History[len(c.History)-1]
		for key, previous := range last.Previous {
			if previous == "" {
				delete(c.Picks, key)
			} else {
				c.Picks[key] = previous
			}
		}
		c.History = c.History[:len(c.History)-1]
		return c, s.Journal.Put("selection", id, c)
	case "必选", "排除":
		c.Picks[photo] = action
	case "恢复推荐":
		delete(c.Picks, photo)
	case "保护画幅":
		c.Frames[photo] = true
	case "解除保护":
		if item.Protect || domain.Protected(c.Requirements) {
			return Selection{}, errors.New("此图继承了画幅保护，不能在选片中解除")
		}
		delete(c.Frames, photo)
	case "替换本组首选":
		for k, old := range j.Items {
			r := c.Ref(old)
			if old.ID != photo && j.GroupKey(k) == j.GroupKey(idx) && (r.Pick == "必选" || r.Pick == "" && old.Rank == "首选") {
				d.Previous[old.ID] = c.Picks[old.ID]
				c.Picks[old.ID] = "排除"
				d.Replaced = append(d.Replaced, old.ID)
			}
		}
		c.Picks[photo] = "必选"
	case "保留要求":
		requirements = strings.TrimSpace(requirements)
		if requirements == "" || len(requirements) > 2048 {
			return Selection{}, errors.New("请填写简短的保留要求")
		}
		c.Requirements = requirements
	default:
		return Selection{}, fmt.Errorf("不支持的选片操作 %q", action)
	}
	if action == "保留要求" && domain.Protected(requirements) {
		for _, i := range j.Items {
			c.Frames[i.ID] = true
		}
	}
	c.History = append(c.History, d)
	return c, s.Journal.Put("selection", id, c)
}
