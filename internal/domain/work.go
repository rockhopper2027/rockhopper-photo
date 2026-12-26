// Package domain defines immutable photo identities, decisions and workflow guards.
package domain

import (
	"fmt"
	"strings"
	"time"
)

type Ref struct {
	ID       int64
	Revision string
	Protect  bool
	Pick     string
}
type Grant struct {
	Role, Connection, URL, Protocol, Model, Purpose, Preview string
	Version                                                  int64
	Approved, Revoked                                        time.Time
}

func (g Grant) Allows(now Grant) bool {
	return !g.Approved.IsZero() && g.Revoked.IsZero() && g.Role == now.Role && g.Connection == now.Connection && g.URL == now.URL && g.Protocol == now.Protocol && g.Model == now.Model && g.Version == now.Version && g.Purpose == now.Purpose && g.Preview == now.Preview
}
func (g Grant) Label() string {
	return fmt.Sprintf("%s · %s · %s · %s", g.Purpose, g.URL, g.Model, g.Preview)
}
func Protected(text string) bool {
	for _, s := range []string{"不要裁", "不裁", "禁止裁", "保持构图", "保留构图", "原画幅", "保护画幅", "不许裁", "不能裁", "不准裁", "不动构图", "不改变构图", "原构图", "避免裁", "不要点修", "no crop"} {
		if strings.Contains(strings.ToLower(text), s) {
			return true
		}
	}
	return false
}

type Journal interface {
	Get(string, int64, any) error
	Put(string, int64, any) error
}
