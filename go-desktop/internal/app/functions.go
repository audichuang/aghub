package app

// The overview of what the app can do. The React app has none.

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/audichuang/aghub/go-desktop/internal/i18n"
	"github.com/audichuang/aghub/go-desktop/internal/kit"
	"github.com/audichuang/aghub/go-desktop/internal/logic"
	"github.com/audichuang/aghub/go-desktop/internal/page/onboarding"
)

// function is one row of the overview. Its sentence is the string
// "functions.<id>".
type function struct {
	id, icon string
	name     string // the string that names it
	href     string // the page it goes to, unless run is set
	run      func()
	// words are what a user may type that is not in the name. They hold all
	// three languages: a Chinese user types "proxy" as well.
	words string
	// names is the name in every language.
	names string
}

// functions is the one list of them. TestEveryPageHasAFunction fails when a
// page is missing.
func (m *Model) functions(addProject func()) []function {
	e := m.env
	panel := func(mode string) func() {
		return m.onSkills(func() { m.openPanel(mode) })
	}
	words := map[string]string{
		"mcp":                "tool server connect context7 json 工具 伺服器 連接 連線 服务器 连接",
		"inferenceProviders": "api key model llm openai endpoint base url 金鑰 模型 供應商 密钥 供应商",
		"skills":             "skill list prompt installed skill.md 清單 已安裝 列表 已安装",
		"coverage":           "matrix table missing share copy give agent 表格 矩陣 缺少 共用 分享 給 覆蓋 矩阵 共享 给 覆盖",
		"skillsSh":           "market marketplace store find discover download install 市集 商店 搜尋 尋找 下載 安裝 市场 搜索 寻找 下载 安装",
		"subAgents":          "subagent assistant role reviewer 助手 角色 子代理",
		"plugins":            "plugin extension marketplace claude 外掛 擴充 市集 插件 扩展",
	}
	var out []function
	for _, x := range logic.SidebarEntries {
		out = append(out, function{id: x.ID, icon: sidebarIcons[x.ID], name: x.LabelKey, href: x.Href, words: words[x.ID]})
	}
	out = append(out,
		function{id: "update", icon: "ArrowPath", name: "functionUpdate", run: m.onSkills(m.offerUpdates),
			words: "upgrade new version latest outdated refresh check sync 同步 升級 新版 版本 最新 過期 檢查 升级 过期 检查"},
		function{id: "repair", icon: "ExclamationTriangle", name: "functionRepair",
			run:   m.onSkills(func() { m.dialogs.Migrate(m.scope.scope, m.scope.path) }),
			words: "fix broken not working cannot open link missing migrate backup restore recover symlink 打不開 不能用 看不到 找不到 打不开 坏掉 壞掉 失效 不見 修好 遷移 備份 還原 救回 坏 失效 不见 迁移 备份 还原 恢复"},
		function{id: "createSkill", icon: "Plus", name: "createSkill", run: panel("create"),
			words: "new write add own 新增 自己寫 撰寫 新建 自己写 编写"},
		function{id: "importFile", icon: "Document", name: "importFromFile", run: panel("import"),
			words: "zip folder archive offline restore backup blocked local 壓縮檔 資料夾 離線 還原 備份 公司 擋 本機 压缩包 文件夹 离线 还原 备份 挡 本地"},
		function{id: "importGit", icon: "GlobeAlt", name: "importFromGitRepository", run: panel("import-github"),
			words: "git github gitlab repository repo url private company clone 儲存庫 網址 私有 公司 倉庫 仓库 网址"},
		function{id: "several", icon: "Tag", name: "functionSeveral", run: m.onSkills(func() {
			if !m.multi.Peek() {
				m.toggleMulti()
			}
		}), words: "delete remove uninstall tag label bulk batch multiple select 刪除 移除 解除安裝 標籤 分類 批次 多選 删除 卸载 标签 分类 批量 多选"},
		function{id: "addProject", icon: "Folder", name: "addProject", run: addProject,
			words: "folder repo workspace directory 資料夾 目錄 工作區 文件夹 目录 工作区"},
		function{id: "appearance", icon: "Sun", name: "appearance", href: "/settings?tab=appearance",
			words: "settings theme dark light mode language font chinese english 設定 主題 深色 淺色 暗色 語言 中文 英文 设置 主题 浅色 语言"},
		function{id: "agents", icon: "Users", name: "agentManagement", href: "/settings?tab=agents",
			words: "settings enable disable hide show claude codex cursor gemini 設定 啟用 停用 隱藏 代理 设置 启用 隐藏"},
		function{id: "integrations", icon: "Key", name: "integrations", href: "/settings?tab=integrations",
			words: "settings credential token password login private github editor terminal 設定 憑證 權杖 密碼 登入 私有 編輯器 设置 凭证 凭据 令牌 密码 登录 编辑器"},
		function{id: "network", icon: "GlobeAlt", name: "networkCheck", href: "/settings?tab=application",
			words: "blocked proxy company firewall vpn certificate offline slow internet connect pac 公司 擋 封鎖 防火牆 代理伺服器 憑證 連不上 連線 網路 上網 挡 屏蔽 防火墙 代理服务器 证书 连不上 网络 上网"},
		function{id: "schedule", icon: "ArrowPath", name: "skillCheckScheduleHeading", href: "/settings?tab=application",
			words: "background automatic daily remind cron timer 自動 每天 背景 提醒 排程 自动 后台 定时 计划"},
		function{id: "logs", icon: "Document", name: "logs", href: "/settings?tab=logs",
			words: "settings error problem debug support export 設定 錯誤 問題 記錄 匯出 设置 错误 问题 记录 导出"},
		function{id: "application", icon: "Cog6Tooth", name: "application", href: "/settings?tab=application",
			words: "settings version about update startup hints notification 設定 版本 關於 更新 開機 提示 通知 设置 关于 开机"},
		function{id: "welcome", icon: "QuestionMarkCircle", name: "showWelcome", run: func() { onboarding.ShowWelcome(e) },
			words: "help start tour guide introduction 說明 幫助 開始 導覽 教學 介紹 帮助 开始 导览 教程 介绍"},
	)
	for _, lang := range []string{"en", "zh-Hans", "zh-Hant"} {
		t := i18n.Load(lang)
		for i := range out {
			out[i].names += " " + strings.ToLower(t.String(out[i].name))
		}
	}
	return out
}

// onSkills runs do on the skills page, once it shows.
func (m *Model) onSkills(do func()) func() {
	return func() {
		if m.q != nil {
			do()
			return
		}
		m.onceShown = do
		m.env.Go("/skills")
	}
}

// offerUpdates shows the row with "update all" even where it was dismissed: it
// is the only place that has the button.
func (m *Model) offerUpdates() {
	m.wantUpdates = true
	m.changed()
	m.refreshSkills()
}

// findFunctions keeps the ones that have the most of the words typed, those
// with a word in the name first.
func (m *Model) findFunctions(all []function, query string) []function {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return all
	}
	var out []function
	best := 0
	named := map[string]int{}
	for _, f := range all {
		name := strings.ToLower(m.t.String(f.name))
		text := name + " " + strings.ToLower(m.t.String("functions."+f.id)) + f.names + " " + f.words
		hits := 0
		if name == strings.Join(terms, " ") {
			named[f.id] = len(terms)
		}
		for _, term := range terms {
			if strings.Contains(name, term) {
				named[f.id]++
			}
			// Chinese is typed with no spaces, and English with endings: a
			// known word inside the one typed counts as well.
			if strings.Contains(text, term) || slices.ContainsFunc(strings.Fields(f.words), func(w string) bool {
				return (utf8.RuneCountInString(w) > 2 || strings.ContainsFunc(w, func(r rune) bool { return unicode.Is(unicode.Han, r) })) &&
					strings.Contains(term, w)
			}) {
				hits++
			}
		}
		if hits > best {
			best, out = hits, nil
		}
		if hits > 0 && hits == best {
			out = append(out, f)
		}
	}
	slices.SortStableFunc(out, func(a, b function) int { return named[b.id] - named[a.id] })
	return out
}

// overview mounts the dialog, and is its entry in the sidebar.
func (m *Model) overview(addProject func()) {
	t := m.t
	open := ui.NewSignal(false)
	ui.Shortcut(appMod(), ui.KeyK, func() { open.Set(true) })
	label := t.T("functionsTitle")
	m.navItem(label, "MagnifyingGlass", func() { open.Set(true) }, false).Children(func() {
		ui.Spacer()
		kit.Line(ui.ShortcutText(appMod(), ui.KeyK), kit.TextXS, kit.LineXS, kit.Muted).Style(s.NoShrink(true)).AccessHidden(true)
	})
	all, window := m.functions(addProject), ui.Current()
	kit.Modal(open, kit.ModalOptions{Title: label, Width: 560, Close: t.T("menu.close")}, func() {
		query := ui.NewSignal("")
		var box *ui.ComboboxParts
		ui.Row().Style(
			s.Height(36), s.NoShrink(true), s.Align(s.Center), s.PaddingX(kit.Space3), s.Gap(kit.Space2), s.Margin(2),
			s.Radius(kit.RadiusField), s.Background(kit.Default),
			s.FocusWithin(s.Shadow(s.BoxShadow{Spread: 2, Color: kit.Accent})),
		).Children(func() {
			kit.Icon("Search", 16, kit.Muted)
			box = ui.ComboboxBase(query)
			box.Input.Placeholder(t.T("functionsSearch")).AutoComplete(ui.AutoCompleteList).Label(t.T("functionsSearch")).
				FocusRing(false).Style(
				s.Grow(1), s.Basis(s.Px(0)), s.Height(20), s.SingleLine(true), s.TextColor(kit.Foreground),
				s.FontSize(kit.TextSm), s.FixedLineHeight(kit.LineSm), s.PlaceholderColor(kit.Muted),
			).Focus()
		})
		box.Inline(func(list ui.Element) {
			// The dialog leaves this much, or its own scrolling takes the field away.
			height := func() float32 { return max(100, min(380, window.Size().Get().Height*.86-145)) }
			list.Label(label).Style(s.Height(height), s.MarginTop(kit.Space3), s.Align(s.Stretch), s.Overflow(s.Scroll))
			// A fill alone is too faint a mark on a contrast theme.
			ring := s.Transparent
			if window.Preferences().HighContrast {
				ring = kit.Accent
			}
			shown := func() []function { return m.findFunctions(all, box.Filter()) }
			ui.For(shown, func(f function) string { return f.id }, func(f function) {
				name, about := t.String(f.name), t.String("functions."+f.id)
				box.Item(name).Label(name).Description(about).Style(
					s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(kit.Space3), s.Padding(kit.Space2, kit.Space3),
					s.Radius(kit.RadiusItem), s.NoShrink(true), s.Cursor(s.CursorPointer), s.Checked(s.Background(kit.Default), s.BorderColor(ring)), s.BorderWidth(1), s.BorderColor(s.Transparent),
				).OnClick(func() {
					open.Set(false)
					if f.run != nil {
						f.run()
					} else {
						m.env.Go(f.href)
					}
				}).Children(func() {
					kit.Icon(f.icon, 16, kit.Muted)
					ui.Column().Style(s.Grow(1), s.Basis(s.Px(0)), s.MinWidth(0)).Children(func() {
						kit.Text(name, kit.TextSm, kit.LineSm, kit.Foreground).Style(s.FontWeight(s.Medium))
						kit.Text(about, kit.TextXS, kit.LineXS, kit.Muted)
					})
				})
			})
			box.Empty(func() {
				kit.Text(t.T("functionsNone"), kit.TextSm, kit.LineSm, kit.Muted).Style(s.Padding(kit.Space3))
			})
		})
	}, nil)
}
