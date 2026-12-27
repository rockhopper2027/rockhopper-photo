package ui

import u "github.com/egoist/mygo/ui"

// One set of optical sizes and strokes keeps labels aligned in all workspaces.
// The current text color also supplies the icon color, including focus states.
func glyph(path string) *u.SVG {
	return u.MustParseSVG([]byte(`<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round" stroke-linecap="round"><path d="` + path + `"/></svg>`))
}

var (
	iconStarFill = u.MustParseSVG([]byte(`<svg width="24" height="24" viewBox="0 0 24 24"><path fill="currentColor" d="M12 2.7L15 9L22 10L17 15L18.2 21.6L12 18.3L5.8 21.6L7 15L2 10L9 9Z"/></svg>`))
	iconLibrary  = glyph("M3 3H10V10H3ZM14 3H21V10H14ZM3 14H10V21H3ZM14 14H21V21H14Z")
	iconPhoto    = glyph("M5 4H19Q21 4 21 6V18Q21 20 19 20H5Q3 20 3 18V6Q3 4 5 4ZM3 17L10 10L16 16L18 14L21 17M17 8A1 1 0 1 1 15 8A1 1 0 1 1 17 8")
	iconLayers   = glyph("M12 3L22 8L12 13L2 8ZM3 12L12 17L21 12M3 16L12 21L21 16")
	iconStudio   = glyph("M3 6H12M17 6H21M3 12H7M12 12H21M3 18H14M19 18H21M12 6A2.5 2.5 0 1 1 17 6A2.5 2.5 0 1 1 12 6M7 12A2.5 2.5 0 1 1 12 12A2.5 2.5 0 1 1 7 12M14 18A2.5 2.5 0 1 1 19 18A2.5 2.5 0 1 1 14 18")
	iconTasks    = glyph("M10 6H21M10 12H21M10 18H21M3 5L4.5 6.5L7 4M3 11L4.5 12.5L7 10M3 17L4.5 18.5L7 16")
	iconSettings = glyph("M9 4L10 2H14L15 4L17 5L19.5 5L21.5 8.5L20 11V13L21.5 15.5L19.5 19H17L15 20L14 22H10L9 20L7 19H4.5L2.5 15.5L4 13V11L2.5 8.5L4.5 5H7ZM16 12A4 4 0 1 1 8 12A4 4 0 1 1 16 12")
	iconFolder   = glyph("M2.5 6Q2.5 4 4.5 4H9L12 7H20Q21.5 7 21.5 9V18Q21.5 20 19.5 20H4.5Q2.5 20 2.5 18ZM3 10H21")
	iconAdd      = glyph("M5 12H19M12 5V19")
	iconBack     = glyph("M20 12H4M11 5L4 12L11 19")
	iconLeft     = glyph("M15 5L8 12L15 19")
	iconRight    = glyph("M9 5L16 12L9 19")
	iconDown     = glyph("M5 9L12 16L19 9")
	iconClose    = glyph("M6 6L18 18M18 6L6 18")
	iconSearch   = glyph("M17 10.5A7 7 0 1 1 3 10.5A7 7 0 1 1 17 10.5M15.5 15.5L21 21")
	iconInfo     = glyph("M21 12A9 9 0 1 1 3 12A9 9 0 1 1 21 12M12 11V16M12 7.5V8")
	iconCheck    = glyph("M5 12L10 17L20 6")
	iconPicked   = glyph("M21 12A9 9 0 1 1 3 12A9 9 0 1 1 21 12M8 12L11 15L16 9")
	iconStar     = glyph("M12 2.7L15 9L22 10L17 15L18.2 21.6L12 18.3L5.8 21.6L7 15L2 10L9 9Z")
	iconExport   = glyph("M4 14V19Q4 21 6 21H18Q20 21 20 19V14M12 15V3M7 8L12 3L17 8")
	iconFlag     = glyph("M5 22V4Q9 1 13 4Q17 7 21 4V15Q17 18 13 15Q9 12 5 15")
	iconFilter   = glyph("M3 6H21M6 12H18M10 18H14")
	iconDate     = glyph("M5 5H19Q21 5 21 7V19Q21 21 19 21H5Q3 21 3 19V7Q3 5 5 5ZM3 10H21M8 3V7M16 3V7M8 15H10")
	iconTime     = glyph("M21 12A9 9 0 1 1 3 12A9 9 0 1 1 21 12M12 7V12L16 14")
	iconRefresh  = glyph("M20 11A8 8 0 1 0 19 16M20 5V11H14")
	iconUndo     = glyph("M9 5L3 11L9 17M4 11H15Q21 11 21 17V19")
	iconChat     = glyph("M5 4H19Q21 4 21 6V16Q21 18 19 18H10L5 21V18Q3 18 3 16V6Q3 4 5 4ZM8 9H16M8 13H13")
	iconCompare  = glyph("M12 2V22M9 5H3V19H9M15 5H21V19H15")
	iconZoom     = glyph("M17 10.5A7 7 0 1 1 3 10.5A7 7 0 1 1 17 10.5M15.5 15.5L21 21M7 10.5H13M10 7.5V13.5")
	iconFocus    = glyph("M3 9V4H8M16 4H21V9M3 15V20H8M16 20H21V15")
	iconMore     = glyph("M5 12H5.2M12 12H12.2M19 12H19.2M5 11.5V12.5M12 11.5V12.5M19 11.5V12.5")
	iconSide     = glyph("M5 4H19Q21 4 21 6V18Q21 20 19 20H5Q3 20 3 18V6Q3 4 5 4ZM10 4V20")
	iconForward  = glyph("M4 12H20M13 5L20 12L13 19")
)

func row(c *u.Context) u.Element             { return u.Row(c).Gap(8).AlignItems(u.Center) }
func spacer(c *u.Context)                    { u.Box(c).Grow(1) }
func label(c *u.Context, s string) u.Element { return u.Text(c, s).TextColor(muted).FontSize(12) }
func title(c *u.Context, s string) u.Element { return u.Text(c, s).Bold().FontSize(20) }
func rule(c *u.Context)                      { u.Box(c).Height(1).Background(line) }
func divider(c *u.Context)                   { u.Box(c).Width(1).Height(18).Margin(0, 5).Background(line) }

func flatButton(c *u.Context, name string, active bool) u.Element {
	b := u.ButtonBase(c).Label(name).Height(34).Gap(8).PaddingX(11).Justify(u.Center).AlignItems(u.Center).Radius(7)
	switch {
	case active:
		b.Background(tint).TextColor(accent)
	case b.Pressed():
		b.Background(line).TextColor(ink)
	case b.Hovered():
		b.Background(raised).TextColor(ink)
	default:
		b.TextColor(secondary)
	}
	return b
}
func quiet(c *u.Context, name string, active bool) u.Element {
	b := u.Button(c, name).Height(32).PaddingX(10).Border(0, line)
	if active {
		b.Background(tint).TextColor(accent)
	} else if !b.Hovered() {
		b.Background(u.Color{}).TextColor(secondary)
	}
	return b
}
func tool(c *u.Context, icon *u.SVG, name string, active bool) u.Element {
	return flatButton(c, name, active).Children(func() {
		u.Icon(c, icon).FontSize(17)
		u.Text(c, name).SingleLine().MinWidth(0)
	})
}
func symbol(c *u.Context, icon *u.SVG, name string, active bool) u.Element {
	return flatButton(c, name, active).Tooltip(name).Padding(0).Width(34).Children(func() {
		u.Icon(c, icon).FontSize(18)
	})
}
func primary(c *u.Context, icon *u.SVG, name string) u.Element {
	b := u.PrimaryButton(c, "").Label(name).Height(36).Gap(7).PaddingX(15).Border(0, line)
	b.Background(accent).TextColor(bg)
	if b.Hovered() {
		b.Background(c.Theme().AccentHover)
	}
	if b.Pressed() {
		b.Background(c.Theme().AccentPressed)
	}
	return b.Children(func() {
		if icon != nil {
			u.Icon(c, icon).FontSize(17)
		}
		u.Text(c, name).SingleLine().Bold()
	})
}
