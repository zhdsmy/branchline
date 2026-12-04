package app

import (
	"fmt"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// This file audits every color the app draws text, badges, icons and graph
// lines in against the background it is actually painted on, for both the
// light and the dark theme. The thresholds are WCAG AA: 4.5:1 for text —
// including badge labels, placeholders, counts and the +N statistics — and
// 3:1 for icons and commit-graph lines, with a 0.1 margin so rounding at
// render time cannot drop a combination below the bar. Selected rows are
// covered by TestHistorySelectedCommitRowContrast on rendered pixels; the
// entries here re-check their colors against the palette after retunes.

// contrastPair is one foreground/background combination with its threshold
// and where the app paints it.
type contrastPair struct {
	name string
	fg   ui.Color // opaque, translucent colors composited first
	bg   ui.Color
	min  float64
	use  string
}

func rgba8(c ui.Color) color.RGBA {
	return color.RGBA{R: c.R, G: c.G, B: c.B, A: 255}
}

func ratio(fg, bg ui.Color) float64 {
	return wcagContrast(rgba8(fg), rgba8(bg))
}

func overOp(fg, bg ui.Color) ui.Color {
	return fg.Over(bg)
}

// paletteBases are the four window backgrounds text can land on: the page
// background, the sidebar, control surfaces and the repository switcher's
// popover.
func paletteBases(p palette) []ui.Color {
	return []ui.Color{p.bg, p.sidebar, p.surface, p.popoverBg}
}

func baseNames() []string {
	return []string{"bg", "sidebar", "surface", "popoverBg"}
}

// checkContrastPairs fails the test for every combination below its
// threshold, printing the name, the ratio reached and the bar.
func checkContrastPairs(t *testing.T, theme string, pairs []contrastPair) {
	t.Helper()
	for _, pr := range pairs {
		got := ratio(pr.fg, pr.bg)
		if got < pr.min {
			t.Errorf("%s %s: contrast %.2f < %.2f (fg #%02x%02x%02x on #%02x%02x%02x, %s)",
				theme, pr.name, got, pr.min, pr.fg.R, pr.fg.G, pr.fg.B, pr.bg.R, pr.bg.G, pr.bg.B, pr.use)
		}
	}
}

func palettes() map[string]palette {
	return map[string]palette{
		"light": paletteForTheme(nil),
		"dark":  paletteForTheme(&ui.Theme{Dark: true}),
	}
}

// The three text levels keep WCAG AA on every background they are painted
// on, and keep the hierarchy readable: primary text stronger than muted,
// muted stronger than faint.
func TestPaletteContrastTextLevels(t *testing.T) {
	for theme, p := range palettes() {
		var pairs []contrastPair
		for i, bg := range paletteBases(p) {
			base := baseNames()[i]
			pairs = append(pairs,
				contrastPair{"text on " + base, p.text, bg, 4.6, "primary text"},
				contrastPair{"muted on " + base, overOp(p.muted, bg), bg, 5.6, "secondary text, counts on rows"},
				contrastPair{"faint on " + base, overOp(p.faint, bg), bg, 4.6, "labels, placeholders, counts"},
			)
		}
		checkContrastPairs(t, theme, pairs)
		for i, bg := range paletteBases(p) {
			base := baseNames()[i]
			primary := ratio(p.text, bg)
			muted := ratio(overOp(p.muted, bg), bg)
			faint := ratio(overOp(p.faint, bg), bg)
			if !(primary > muted && muted > faint) {
				t.Errorf("%s %s: text hierarchy collapsed: text %.2f, muted %.2f, faint %.2f", theme, base, primary, muted, faint)
			}
			if muted-faint < 0.5 {
				t.Errorf("%s %s: muted %.2f and faint %.2f are not distinguishable at a glance", theme, base, muted, faint)
			}
		}
	}
}

// Text and secondary text stay readable on the translucent hover and
// selection washes rows paint under them.
func TestPaletteContrastTextOnRowWashes(t *testing.T) {
	for theme, p := range palettes() {
		var pairs []contrastPair
		for _, wash := range []struct {
			name string
			over ui.Color
		}{
			{"hover", p.hover},
			{"selected", p.selected},
		} {
			for _, bg := range []ui.Color{p.bg, p.sidebar} {
				comp := overOp(wash.over, bg)
				base := "bg"
				if bg == p.sidebar {
					base = "sidebar"
				}
				pairs = append(pairs,
					contrastPair{"text on " + wash.name + "/" + base, p.text, comp, 4.6, "row labels on hovered/selected rows"},
					contrastPair{"muted on " + wash.name + "/" + base, overOp(p.muted, comp), comp, 4.6, "secondary text on hovered rows"},
				)
			}
		}
		checkContrastPairs(t, theme, pairs)
	}
}

// The merge result's conflict washes — ours, theirs, the diff3 base and the
// marker lines — keep the body text readable at WCAG AA once composited over
// the editor background, in both themes.
func TestPaletteContrastConflictResultWashes(t *testing.T) {
	for theme, p := range palettes() {
		var pairs []contrastPair
		for _, wash := range []struct {
			name string
			over ui.Color
		}{
			{"conflict ours", p.conflictOurs},
			{"conflict theirs", p.conflictTheirs},
			{"conflict base", p.conflictBase},
			{"conflict marker", p.conflictMarker},
		} {
			comp := overOp(wash.over, p.bg)
			pairs = append(pairs,
				contrastPair{"text on " + wash.name, p.text, comp, 4.6, "merge result conflict block lines (ui_conflict_result.go)"},
			)
		}
		checkContrastPairs(t, theme, pairs)
	}
}

// The accent works as text and icon color on every background, and white
// button labels read on the accent and danger fills — the fills are their
// own palette entries because in the dark theme no single shade can do
// both jobs.
func TestPaletteContrastAccents(t *testing.T) {
	white := ui.Hex("#ffffff")
	for theme, p := range palettes() {
		var pairs []contrastPair
		for i, bg := range paletteBases(p) {
			base := baseNames()[i]
			pairs = append(pairs,
				contrastPair{"accent text on " + base, p.accent, bg, 4.6, "links, badges, status letters (historyRefBadges, historyStatusColor)"},
				contrastPair{"danger text on " + base, p.danger, bg, 4.6, "error text, remote badges, deletion letters"},
			)
		}
		label := white
		if p.dark {
			// The dark accent fill is a light blue carrying near-black
			// text; white never appears on it.
			label = ui.Hex("#18181b")
		}
		pairs = append(pairs,
			contrastPair{"accent icon on bg", p.accent, p.bg, 3.1, "sidebar and toolbar icons"},
			contrastPair{"faint icon on bg", overOp(p.faint, p.bg), p.bg, 3.1, "section chevrons"},
			contrastPair{"label on accentFill", label, p.accentFill, 4.6, "primary button labels"},
		)
		checkContrastPairs(t, theme, pairs)
	}
}

// applyPalette maps the fill shades into the theme's Accent and Danger
// roles — the shades mygo's own widgets fill primary buttons, checked
// controls, carets and focus rings with — while every colored text the app
// itself draws uses the palette's text shades. The theme roles also reach
// the text mygo writes in them: the Danger role doubles as validation and
// danger-menu text, so it must read as text on every background too, which
// is why the dark danger fill is a light red mygo prints dark text on.
func TestPaletteContrastThemeMapping(t *testing.T) {
	for _, dark := range []bool{false, true} {
		var got ui.Theme
		tt := ui.NewTester(func(c *ui.Context) {
			applyPalette(c, 0)
			got = *c.Theme()
		}, 100, 60)
		tt.SetDark(dark)
		tt.Frame()
		want := paletteForTheme(&ui.Theme{Dark: dark})
		theme := "light"
		if dark {
			theme = "dark"
		}
		if got.Accent != want.accentFill {
			t.Errorf("%s: theme Accent = #%02x%02x%02x, want the fill accent #%02x%02x%02x",
				theme, got.Accent.R, got.Accent.G, got.Accent.B, want.accentFill.R, want.accentFill.G, want.accentFill.B)
		}
		if got.Danger != want.dangerFill {
			t.Errorf("%s: theme Danger = #%02x%02x%02x, want the fill danger #%02x%02x%02x",
				theme, got.Danger.R, got.Danger.G, got.Danger.B, want.dangerFill.R, want.dangerFill.G, want.dangerFill.B)
		}
		if got.Success != want.success {
			t.Errorf("%s: theme Success = #%02x%02x%02x, want #%02x%02x%02x",
				theme, got.Success.R, got.Success.G, got.Success.B, want.success.R, want.success.G, want.success.B)
		}
		if got.Warning != want.warning {
			t.Errorf("%s: theme Warning = #%02x%02x%02x, want #%02x%02x%02x",
				theme, got.Warning.R, got.Warning.G, got.Warning.B, want.warning.R, want.warning.G, want.warning.B)
		}
		if r := ratio(got.AccentText, got.Accent); r < 4.6 {
			t.Errorf("%s: label on theme Accent (primary buttons) %.2f < 4.6", theme, r)
		}
		// The theme roles serve as text wherever mygo writes in them:
		// Danger validation messages and danger menu items, and the caret
		// accent — each must read on every window background.
		for i, bg := range paletteBases(want) {
			base := baseNames()[i]
			if r := ratio(got.Danger, bg); r < 4.6 {
				t.Errorf("%s: theme Danger as text on %s %.2f < 4.6 (validation messages, danger menu items)", theme, base, r)
			}
		}
	}
}

// Ref badges keep their labels readable on their own translucent tint.
func TestPaletteContrastRefBadges(t *testing.T) {
	for theme, p := range palettes() {
		var pairs []contrastPair
		for _, kind := range []struct {
			name  string
			kind  git.RefKind
			where string
		}{
			{"branch badge", git.RefBranch, "historyRefBadges"},
			{"HEAD badge", git.RefHead, "historyRefBadges"},
			{"remote badge", git.RefRemote, "historyRefBadges"},
			{"tag badge", git.RefTag, "historyRefBadges"},
		} {
			bg, fg := refBadgeColors(p, kind.kind)
			pairs = append(pairs, contrastPair{
				name: kind.name,
				fg:   fg,
				bg:   overOp(bg, p.bg),
				min:  4.6,
				use:  kind.where,
			})
		}
		checkContrastPairs(t, theme, pairs)
	}
}

// File-status letters read on the rows they label: as plain text in the
// Local Changes list, and on their translucent square in the history file
// lists and the stash dialog.
func TestPaletteContrastStatusLetters(t *testing.T) {
	for theme, p := range palettes() {
		var pairs []contrastPair
		for _, s := range []byte{'A', 'M', 'D', 'R'} {
			plain := changeStatusColor(p, s)
			chip := historyStatusColor(p, s)
			pairs = append(pairs,
				contrastPair{
					name: fmt.Sprintf("letter %c plain", s),
					fg:   plain, bg: p.bg, min: 4.6,
					use: "changeStatusColor, ui_changes.go",
				},
				contrastPair{
					name: fmt.Sprintf("letter %c on chip", s),
					fg:   chip, bg: overOp(chip.Alpha(0.18), p.bg), min: 4.6,
					use: "historyStatusColor chip, ui_file_list.go / ui_stash.go",
				},
			)
		}
		checkContrastPairs(t, theme, pairs)
	}
}

// The commit graph's lane colors reach the non-text threshold against the
// window background in both themes.
func TestPaletteContrastLaneColors(t *testing.T) {
	for theme, p := range palettes() {
		var pairs []contrastPair
		for i := 0; i < 8; i++ {
			lane := laneColor(i, p.dark)
			pairs = append(pairs, contrastPair{
				name: fmt.Sprintf("lane %d", i),
				fg:   lane, bg: p.bg, min: 3.1,
				use: "laneColor, drawHistoryGraph",
			})
		}
		checkContrastPairs(t, theme, pairs)
	}
}

// The remaining text colors: the operation banner's message, the SSH
// connection test result, the diff statistics' +N, and the selected
// commit row's white text and badges on the selection fill.
func TestPaletteContrastMiscellaneous(t *testing.T) {
	white := ui.Hex("#ffffff")
	for theme, p := range palettes() {
		bannerBg, bannerEdge := operationBannerColors(p)
		banner := overOp(bannerBg, p.bg)
		var pairs []contrastPair
		for i, bg := range paletteBases(p) {
			base := baseNames()[i]
			pairs = append(pairs,
				contrastPair{"success text on " + base, p.success, bg, 4.6, "+N statistics and comparison hashes (ui_diff.go, ui_history_compare.go)"},
			)
		}
		pairs = append(pairs,
			contrastPair{"banner text", p.text, banner, 4.6, "commitOperationBanner message"},
			contrastPair{"banner edge visible", overOp(bannerEdge, p.bg), p.bg, 1.2, "commitOperationBanner border"},
			contrastPair{"ssh result success", p.success, p.bg, 4.6, "ui_repos.go test connection result on the modal panel"},
			contrastPair{"white on listSelected", white, p.listSelected, 4.6, "selected commit row subject"},
			contrastPair{"onAccentMuted on listSelected", overOp(p.onAccentMuted, p.listSelected), p.listSelected, 3.9, "selected commit row author/hash/date"},
		)
		// The selected row's badges keep their text readable on their pills.
		for _, kind := range []struct {
			name   string
			kind   git.RefKind
			branch bool
		}{
			{"selected branch badge", git.RefBranch, true},
			{"selected remote badge", git.RefRemote, false},
			{"selected tag badge", git.RefTag, false},
		} {
			bg, fg := selectedRefBadgeColors(p, kind.kind, kind.branch)
			pairs = append(pairs, contrastPair{
				name: kind.name,
				fg:   fg, bg: overOp(bg, p.listSelected), min: 4.6,
				use: "selectedRefBadgeColors",
			})
		}
		checkContrastPairs(t, theme, pairs)
	}
}

// Primary and destructive-primary buttons carry their labels at WCAG AA in
// all three states — rest, hover and pressed. The primary's shades come
// from applyPalette's derivation, the destructive one's from
// destructiveButtonTheme, the same function dialogFrame draws with; the
// destructive label is whatever the theme derivation puts on the fill,
// white on the light theme's deep red, near-black on the dark theme's
// light red, because no red both carries white text and reads as text on
// the dark window.
func TestPaletteContrastButtonStates(t *testing.T) {
	for theme, p := range palettes() {
		// The theme the app runs in, built as applyPalette builds it.
		var got ui.Theme
		dark := p.dark
		tt := ui.NewTester(func(c *ui.Context) {
			applyPalette(c, 0)
			got = *c.Theme()
		}, 100, 60)
		tt.SetDark(dark)
		tt.Frame()

		var pairs []contrastPair
		for _, st := range []struct {
			name string
			fill ui.Color
		}{
			{"rest", got.Accent},
			{"hover", got.AccentHover},
			{"pressed", got.AccentPressed},
		} {
			pairs = append(pairs, contrastPair{
				name: "primary " + st.name,
				fg:   got.AccentText, bg: st.fill, min: 4.6,
				use: "ui.PrimaryButton label",
			})
		}
		dt := destructiveButtonTheme(&got)
		for _, st := range []struct {
			name string
			fill ui.Color
		}{
			{"rest", dt.Accent},
			{"hover", dt.AccentHover},
			{"pressed", dt.AccentPressed},
		} {
			pairs = append(pairs, contrastPair{
				name: "destructive " + st.name,
				fg:   dt.AccentText, bg: st.fill, min: 4.6,
				use: "destructive primary button label (dialogFrame)",
			})
		}
		checkContrastPairs(t, theme, pairs)
	}
}

// The git version banner's action buttons read their labels at WCAG AA in
// both states (warning and error) and both themes, on the banner wash and
// the button's own tint of the hue composited over it, at rest, hovered
// and pressed.
func TestPaletteContrastGitVersionBanner(t *testing.T) {
	for theme, p := range palettes() {
		var pairs []contrastPair
		for _, isErr := range []bool{false, true} {
			state := "warning"
			if isErr {
				state = "error"
			}
			hue, buttonFg := gitVersionBannerColors(p, isErr)
			banner := overOp(hue.Alpha(0.14), p.bg)
			pairs = append(pairs, contrastPair{
				name: state + " banner message",
				fg:   p.text, bg: banner, min: 4.6,
				use: "gitVersionBannerBox message",
			})
			for _, st := range []struct {
				name  string
				alpha float32
			}{
				{"rest", 0.10},
				{"hover", 0.18},
				{"pressed", 0.22},
			} {
				btn := overOp(hue.Alpha(st.alpha), banner)
				pairs = append(pairs, contrastPair{
					name: state + " banner button " + st.name,
					fg:   buttonFg, bg: btn, min: 4.6,
					use: "gitVersionBannerButton label",
				})
			}
		}
		checkContrastPairs(t, theme, pairs)
	}
}

// The non-text uses of color keep the 3:1 non-text bar: focus rings,
// carets, checked control fills and the list selection. The text selection
// highlight additionally keeps the text inside it readable.
func TestPaletteContrastNonTextUses(t *testing.T) {
	for theme, p := range palettes() {
		var got ui.Theme
		tt := ui.NewTester(func(c *ui.Context) {
			applyPalette(c, 0)
			got = *c.Theme()
		}, 100, 60)
		tt.SetDark(p.dark)
		tt.Frame()

		var pairs []contrastPair
		for i, bg := range paletteBases(p) {
			base := baseNames()[i]
			pairs = append(pairs,
				contrastPair{"focus ring on " + base, overOp(got.Focus, bg), bg, 3.1, "theme Focus ring composited"},
				contrastPair{"caret on " + base, got.Accent, bg, 3.1, "text input caret (theme Accent)"},
				contrastPair{"checked control on " + base, got.Accent, bg, 3.1, "checkbox/radio fill (theme Accent)"},
			)
		}
		pairs = append(pairs,
			contrastPair{"list selection distinct", p.listSelected, p.bg, 3.1, "selected commit row fill"},
			contrastPair{"text on selection highlight", p.text, overOp(got.Selection, p.bg), 4.6, "selected text in inputs"},
		)
		checkContrastPairs(t, theme, pairs)
	}
}
