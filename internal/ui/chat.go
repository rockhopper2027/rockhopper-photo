package ui

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	cat "autophoto/internal/adapters/catalog"
	api "autophoto/internal/adapters/modelapi"
	"autophoto/internal/app"
	"autophoto/internal/app/agent"
	"autophoto/internal/app/jobs"
	"autophoto/internal/domain"
	u "github.com/egoist/mygo/ui"
)

func (a *Desktop) refreshMessages() {
	a.work(func() error { m, e := a.w.Messages(a.ctx); a.post(func() { a.messages = m }); return e })
}
func (a *Desktop) composer(c *u.Context) {
	rule(c)
	scope := a.scopeLabel()
	if a.page == gallery && a.scopeChoice == "结果" {
		scope = a.pageLabel()
	}
	jobScope := (a.page == tasks || a.page == studio) && a.job().ID != 0
	if jobScope {
		scope = fmt.Sprintf("任务 %d 张", len(a.job().Items))
	}
	if a.page == viewer && len(a.viewRefs) > 0 {
		scope = fmt.Sprintf("当前 %d 张", len(a.viewRefs))
	}
	row(c).Gap(4).Children(func() {
		if jobScope {
			if quiet(c, scope, true).Tooltip("在照片库查看全部任务照片").Clicked() {
				a.show(cat.Query{IDs: refIDs(a.job().Refs())})
			}
		} else if a.page == gallery && a.selection.Len() > 0 {
			if quiet(c, scope, true).Tooltip("切换已选照片与当前页").Clicked() {
				if a.scopeChoice == "结果" {
					a.scopeChoice = ""
				} else {
					a.scopeChoice = "结果"
				}
			}
		} else {
			label(c, scope).TextColor(accent)
		}
		spacer(c)
		u.Select(c, &a.trialCount, trialOptions).Label("试色数量").MinWidth(0).Width(124)
	})
	input := u.TextInput(c, &a.prompt).Label("创作要求").Height(42).Placeholder("找照片，或描述想要的效果…")
	if a.focus {
		input.Focus()
		a.focus = false
	}
	row(c).Children(func() {
		label(c, "Enter 发送").Grow(1)
		if a.responding {
			if u.Button(c, "停止").Clicked() && a.chatCancel != nil {
				a.chatCancel()
			}
		} else if primary(c, iconForward, "发送").Disabled(strings.TrimSpace(a.prompt) == "").Clicked() || input.Submitted() {
			a.submit()
		}
	})
}

var trialOptions = []string{"试色 1 张", "试色 2 张", "试色 3 张", "跳过试色"}

func (a *Desktop) chatPanel(c *u.Context) {
	u.Column(c.Key("assistant")).Width(334).Background(panel).Border(1, line).BorderWidth(0, 0, 0, 1).Padding(16).Gap(12).Children(func() {
		row(c).Children(func() {
			title(c, "创作对话").FontSize(17)
			spacer(c)
			name := "收起"
			if a.page == studio && a.narrow {
				name = "返回操作"
			}
			if quiet(c, name, false).Clicked() {
				a.closeChat()
			}
		})
		if a.partial != "" {
			u.Text(c, short(a.partial, 140)).TextColor(accent)
		}
		if len(a.proposals) > 0 {
			u.Scroll(c).MaxHeight(258).Padding(10).Gap(6).Radius(8).Background(tint).Children(func() {
				label(c, fmt.Sprintf("待确认计划 · %d 张", len(a.proposed)))
				for k, p := range a.proposals {
					if u.Button(c.Key(k), fmt.Sprintf("%d   %s", k+1, actionName(p.Name))).Clicked() {
						a.applyStep(p, k)
					}
					label(c, short(p.Instruction, 50))
				}
			})
		}
		if a.config.loaded && a.config.assigned[0] == "" {
			label(c, "尚未连接对话模型。你仍可搜索照片、使用本地初筛和查看任务进度。").LineHeight(1.6)
			if tool(c, iconSettings, "设置模型连接", false).Background(raised).Clicked() {
				a.configure(false)
				a.config.reason = "分配「对话派单」后返回，保留对话草稿。"
			}
		}
		u.Scroll(c).Grow(1).MinHeight(0).Gap(12).Children(func() {
			if len(a.messages) == 0 && len(a.connections) > 0 {
				u.Column(c).Gap(12).MarginTop(14).Children(func() {
					label(c, "选择一句作为起点")
					for _, text := range []string{"找出四星及以上的照片", "每组相似照片挑一张", "提亮暗部，保留高光和构图"} {
						if u.Button(c, text).Justify(u.Start).Height(38).Clicked() {
							a.prompt = text
							a.focus = true
						}
					}
					label(c, "首次发送文字前会请你确认。发送照片预览需要另行授权。").LineHeight(1.6)
				})
			}
			for _, m := range a.messages {
				u.Column(c.Key(m.ID)).Padding(10).Gap(7).Background(raised).Radius(7).Children(func() {
					role := map[string]string{"local": "本地记录", "user": "你", "assistant": "模型回复"}[m.Role]
					label(c, role+"  ·  "+time.Unix(0, m.ID).Format("15:04")).TextColor(accent)
					if m.Job == 0 || m.Role != "local" || !strings.HasPrefix(m.Text, "已创建 ") {
						u.Text(c, m.Text).FontSize(13).LineHeight(1.55)
					}
					if len(m.Plan) > 0 && u.Button(c, "查看计划").Clicked() {
						a.proposals = m.Plan
						a.proposed = m.Scope
						a.planParent = m.Parent
						a.planText = m.Request
						a.planID = m.ID
					}
					if m.Job != 0 {
						for _, j := range a.jobs {
							if j.ID == m.Job {
								label(c, j.Summary())
								for _, item := range j.Items {
									if item.State == jobs.Delivered && u.Button(c.Key(item.ID), fmt.Sprintf("查看成片 · 照片 %d", item.ID)).Clicked() {
										a.currentJob = j.ID
										a.openReceipt(item)
									}
								}
								break
							}
						}
					}
					if m.Job != 0 && u.Button(c, "打开任务").Clicked() {
						a.currentJob = m.Job
						a.nav(studio)
					}
					if len(m.Scope) > 0 && u.Button(c, fmt.Sprintf("结果 #%d   ·   %d 张", m.Number, len(m.Scope))).Clicked() {
						a.show(cat.Query{IDs: refIDs(m.Scope)})
					}
				})
			}
		})
		a.composer(c)
	})
}
func actionName(name string) string {
	return map[string]string{"inspect_photos": "识别", "classify_photos": "分类", "select_photos": "分组选片", "create_edit_plan": "试色与修图", "render_preview": "试色", "render_photos": "显影", "review_photos": "复审", "export_photos": "确认导出", "add_tags": "添加标签", "create_album": "新建相册"}[name]
}
func (a *Desktop) applyStep(p agent.Proposal, index int) {
	step, err := a.resolveStep(p, index)
	if err != nil {
		a.notice = err.Error()
		return
	}
	if step.open.ID != 0 {
		a.currentJob = step.open.ID
		a.nav(studio)
		return
	}
	refs := step.refs
	switch p.Name {
	case "add_tags", "create_album":
		a.work(func() error {
			ps, err := a.w.Library.List(a.ctx, cat.Query{IDs: refIDs(refs), Limit: -1})
			if err != nil {
				return err
			}
			a.post(func() {
				if p.Name == "add_tags" {
					a.organize(ps, cat.Change{AddTags: strings.FieldsFunc(p.Instruction, func(r rune) bool { return r == ',' || r == '，' })}, "添加 "+p.Instruction)
				} else {
					a.makeAlbum(ps, p.Instruction)
				}
			})
			return nil
		})
	default:
		kind := jobs.Edit
		switch p.Name {
		case "inspect_photos", "classify_photos":
			kind = jobs.Inspect
		case "select_photos":
			kind = jobs.Select
		default:
			if !editProposal(p.Name) {
				a.notice = "不支持的操作"
				return
			}
		}
		a.proposeOnce(kind, step.prompt, refs, step.parent, step.request)
	}
}

var ordinal = regexp.MustCompile(`第\s*([0-9]+|[一二三四五六七八九十])\s*(张|组)`)
var versionNo = regexp.MustCompile(`第\s*([0-9]+|[一二三四五六七八九十])\s*版`)

func number(s string) int {
	n, e := strconv.Atoi(s)
	if e == nil {
		return n
	}
	return strings.Index("一二三四五六七八九十", s)/3 + 1
}

var resultNo = regexp.MustCompile(`结果\s*#?([0-9]+)`)

// The composer scope switch is not permission to broaden toolbar actions.
func (a *Desktop) chatPhotos() []cat.Photo {
	if a.page == gallery && a.scopeChoice == "结果" {
		return a.photos
	}
	return a.scope()
}

func (a *Desktop) submit() {
	input := strings.TrimSpace(a.prompt)
	if input == "" || a.responding {
		return
	}
	a.chat = true
	j := a.job()
	refs := a.actionRefs(a.chatPhotos())
	parent := int64(0)
	if (a.page == studio || a.page == tasks) && j.ID != 0 {
		refs = j.Refs()
		if j.Kind == jobs.Select && j.State == jobs.Done && (strings.Contains(input, "首选") || strings.Contains(input, "修图") || strings.Contains(input, "试色") || strings.Contains(input, "调成")) {
			refs = a.choices(j.ID).Final(j)
		}
		parent = j.ID
	}
	if a.page == viewer && len(a.viewRefs) > 0 {
		refs = a.viewRefs
		if a.previous == studio || a.previous == tasks {
			parent = j.ID
		}
	}
	if m := versionNo.FindStringSubmatch(input); m != nil && !strings.Contains(input, "再试") {
		n := number(m[1])
		var version jobs.Job
		for _, v := range a.versions(j) {
			if a.version(v) == n && !v.DeliveryOnly {
				version = v
				break
			}
		}
		if n < 1 || version.ID == 0 || parent == 0 {
			a.notice = "请先在创作空间打开对应作品，核对版本号"
			return
		}
		a.currentJob = version.ID
		a.page = studio
		a.prompt = ""
		if version.State == jobs.Trial && (strings.Contains(input, "用") || strings.Contains(input, "确认")) && !strings.Contains(input, "不用") && !strings.Contains(input, "别用") && !strings.Contains(input, "不要") {
			a.ask(fmt.Sprintf("采用第 %d 版并继续原名单的显影和复审？导出前还会确认。", n), func() { a.run(version, "采用", "", 0) })
		} else {
			a.notice = fmt.Sprintf("已打开第 %d 版，请核对名单和交付状态", n)
		}
		return
	}
	named, filtered, specified, err := a.w.NamedScope(a.ctx, input)
	if err != nil {
		a.notice = err.Error()
		return
	}
	if specified {
		if len(named) == 0 {
			a.notice = "指定范围为空"
			return
		}
		refs = named
		input = filtered
		parent = 0
	}
	if !specified && (strings.Contains(input, "上一批") || strings.Contains(input, "刚才那几张")) {
		refs = nil
		for _, m := range a.messages {
			if len(m.Scope) > 0 && m.Role != "user" {
				refs = m.Scope
				parent = m.Job
				break
			}
		}
	}
	if m := resultNo.FindStringSubmatch(input); m != nil && !specified {
		n, _ := strconv.Atoi(m[1])
		pos := slices.IndexFunc(a.messages, func(m app.Message) bool { return m.Number == n })
		if pos < 0 {
			a.notice = "找不到结果编号"
			return
		}
		refs = a.messages[pos].Scope
		parent = a.messages[pos].Job
	}
	if len(ordinal.FindAllString(input, 2)) > 1 && !specified {
		a.notice = "提到多个序号，请在图库中勾选要处理的照片"
		return
	}
	if m := ordinal.FindStringSubmatch(input); m != nil && !specified {
		n := number(m[1])
		if m[2] == "张" {
			if n < 1 || n > len(refs) {
				a.notice = "序号不在当前名单中"
				return
			}
			refs = refs[n-1 : n]
		} else {
			if j.Kind != jobs.Select || a.page != tasks && a.page != studio {
				a.notice = "请先打开对应的选片任务，再指定组号"
				return
			}
			var groups []string
			for k := range j.Items {
				if !slices.Contains(groups, j.GroupKey(k)) {
					groups = append(groups, j.GroupKey(k))
				}
			}
			if n < 1 || n > len(groups) {
				a.notice = "组号无效"
				return
			}
			refs = nil
			for k, i := range j.Items {
				if j.GroupKey(k) == groups[n-1] {
					refs = append(refs, a.choices(j.ID).Ref(i))
				}
			}
			if strings.Contains(input, "换成") || strings.Contains(input, "替换") {
				var selected []domain.Ref
				for _, r := range refs {
					if a.selection.Has(r.ID) {
						selected = append(selected, r)
					}
				}
				if len(selected) != 1 {
					a.notice = "请在该组中勾选一张，或点击照片旁的「替换本组首选」"
					return
				}
				target := selected[0]
				a.ask(fmt.Sprintf("第 %d 组改用照片 %d，原首选将排除。", n, target.ID), func() {
					a.decide(j.ID, target.ID, "替换本组首选", "")
					if domain.Protected(input) || strings.Contains(input, "保留") {
						a.decide(j.ID, target.ID, "保留要求", input)
					}
					a.prompt = ""
					a.localReply(input, "已更新选片名单，请核对保护与复审要求", a.choices(j.ID).Final(j), j.ID)
				})
				return
			}
		}
	}
	status := "暂无任务"
	if j.ID != 0 {
		status = j.Summary()
	}
	if strings.Contains(input, "完成了几张") || strings.Contains(input, "任务进度") || strings.Contains(input, "完成多少") {
		a.prompt = ""
		a.localReply(input, status, nil, j.ID)
		return
	}
	if len(refs) == 0 && (strings.Contains(input, "上一批") || strings.Contains(input, "结果") || strings.Contains(input, "刚才")) {
		a.notice = "未找到明确范围，请选择结果卡"
		return
	}
	conn, e := a.w.Models.Role(a.ctx, jobs.Chat)
	if e != nil {
		a.configure(false)
		a.config.reason = "分配「对话派单」后返回，保留对话草稿。文字和照片不会自动发送。"
		return
	}
	recipient := fmt.Sprintf("%s/%d", conn.ID, conn.Version)
	send := func() {
		a.approvals[recipient] = true
		a.prompt = ""
		a.dispatch(conn, recipient, input, refs, status, parent)
	}
	if !a.approvals[recipient] {
		a.askFor("确认发送对话", "允许向 "+conn.BaseURL+" · "+conn.Model+" 发送本次会话文字、必要上下文、范围计数和工具摘要？不附加原片信息或图片，服务方可能留存。", send)
	} else {
		send()
	}
}
func (a *Desktop) localReply(input, text string, refs []domain.Ref, job int64) {
	a.work(func() error {
		if err := a.w.Record(app.Message{Role: "user", Text: input}); err != nil {
			return err
		}
		if err := a.w.Record(app.Message{Role: "local", Text: text, Scope: refs, Job: job}); err != nil {
			return err
		}
		a.post(a.refreshMessages)
		return nil
	})
}
func (a *Desktop) dispatch(conn api.Connection, recipient, input string, refs []domain.Ref, status string, parent int64) {
	ctx, cancel := context.WithCancel(a.ctx)
	a.chatCancel = cancel
	a.responding = true
	a.partial = "正在分析要求…"
	a.proposals = nil
	turn := agent.Turn{Client: a.w.Client, Resolve: func(ctx context.Context) (api.Connection, string, error) { return a.w.Resolve(ctx, jobs.Chat) }, Version: conn.Version, ID: conn.ID, Search: a.w.Library.Search, Status: status, Scope: refIDs(refs)}
	for k := min(7, len(a.messages)-1); k >= 0; k-- {
		m := a.messages[k]
		if m.Recipient == recipient && (m.Role == "user" || m.Role == "assistant") {
			turn.History = append(turn.History, api.Message{Role: m.Role, Text: short(m.Text, 800)})
		}
	}
	a.work(func() error {
		defer func() { cancel(); a.post(func() { a.responding = false; a.partial = ""; a.refreshMessages() }) }()
		if err := a.w.Record(app.Message{Role: "user", Text: input, Recipient: recipient}); err != nil {
			return err
		}
		var stream strings.Builder
		var tick time.Time
		reply, err := turn.Ask(ctx, input, func(event api.Event) {
			stream.WriteString(event.Text)
			if time.Since(tick) > 120*time.Millisecond {
				tick = time.Now()
				s := stream.String()
				a.post(func() { a.partial = s })
			}
		})
		if err != nil {
			return err
		}
		if reply.Search != nil {
			var photos []cat.Photo
			for _, h := range reply.Search.Hits {
				if h.Evidence == cat.Match {
					photos = append(photos, h.Photo)
				}
			}
			refs = a.w.Refs(photos)
		}
		if len(reply.Steps) > 0 {
			reply.Text += "\n计划等待确认，尚未执行。"
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		replyID := time.Now().UnixNano()
		if err := a.w.Record(app.Message{ID: replyID, Role: "assistant", Text: reply.Text, Scope: refs, Recipient: recipient, Plan: reply.Steps, Request: input, Parent: parent}); err != nil {
			return err
		}
		a.post(func() {
			a.planID = replyID
			a.proposals = reply.Steps
			a.proposed = refs
			a.planText = input
			a.planParent = parent
			if reply.Search != nil {
				a.back = append(a.back, a.query)
				a.show(reply.Query)
				a.expandedEvidence = true
			}
		})
		return nil
	})
}
