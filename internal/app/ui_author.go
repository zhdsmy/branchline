package app

import (
	"unicode"

	"github.com/egoist/mygo/ui"
)

// The author avatar cell of the commit rows: the small initials circle of
// ui.Avatar left of the author name, shared by the commit rows of the
// History page, the file history and the search results, so the three draw
// one author the same way, and by the Author row of the commit detail.
//
// ui.Avatar sizes itself to the theme: the circle is the theme's FontSize
// times 2.25 — about 29 DIP at the default, taller than the 24 DIP rows —
// and the initials' font is fixed at circle×0.4 when the widget builds.
// Shrinking the returned element with Size would narrow the circle but not
// the glyphs, clipping the initials, so the cell builds it inside a Themed
// column whose FontSize is scaled down instead, as the destructive button
// of the dialogs re-themes its accent.

const (
	// authorAvatarRowSize is the side of the initials circle in the commit
	// rows: 16 DIP leaves 4 DIP of air above and below inside the 24 DIP
	// rows.
	authorAvatarRowSize = 16.0
	// authorAvatarDetailSize is the side in the commit detail, where the
	// author line stands alone and reads larger.
	authorAvatarDetailSize = 20.0
	// authorAvatarCellGap is the gap between the circle and the name in the
	// commit rows.
	authorAvatarCellGap = 5.0
	// authorNameWidth is the width the name column always had. The cell
	// wraps avatar, gap and name, so the name keeps every DIP of it and a
	// long name truncates exactly where it did before the avatar.
	authorNameWidth = 110.0
)

// authorAvatarThemes caches the scaled-down themes the avatars build with:
// a copy of the surrounding theme with its FontSize set to circle÷2.25. A
// commit list rebuilds its visible rows every frame, so the copies are
// computed once per font or appearance change instead of once per row per
// frame. Keying on FontSize, Font and Dark avoids stale theme fields across
// runtime light/dark switches while staying stable when the window theme
// struct is rebuilt each frame.
type authorAvatarThemes struct {
	baseFontSize float32
	baseFont     string
	baseDark     bool
	sizes        map[float32]*ui.Theme
}

// theme returns the avatar theme of one circle size for a base theme,
// recomputing the cache when the base font or appearance changes.
func (th *authorAvatarThemes) theme(base *ui.Theme, size float32) *ui.Theme {
	if th.sizes == nil || th.baseFontSize != base.FontSize || th.baseFont != base.Font || th.baseDark != base.Dark {
		th.baseFontSize = base.FontSize
		th.baseFont = base.Font
		th.baseDark = base.Dark
		th.sizes = map[float32]*ui.Theme{}
	}
	if t, ok := th.sizes[size]; ok {
		return t
	}
	scaled := *base
	scaled.FontSize = size / 2.25
	th.sizes[size] = &scaled
	return &scaled
}

// authorAvatarState is the app's avatar state in featureStates.
type authorAvatarState struct {
	themes authorAvatarThemes
}

func (a *app) authorAvatars() *authorAvatarState {
	return appFeatureState(a, func() *authorAvatarState { return &authorAvatarState{} })
}

// authorHasInitials reports whether the author name yields any initial, as
// mygo's initials reads it: a letter or a digit. Without one the avatar is
// a bare color block that says nothing, so the rows and the detail skip it.
func authorHasInitials(name string) bool {
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// authorAvatar draws the initials circle of one author at side size DIP,
// the font scaled down with it through a re-themed wrapper so the
// initials are never clipped. It is hidden from assistive technology with
// AccessHidden — which drops the element and its children from the
// accessibility tree and from the names their parents read, where RoleNone
// would leave the initials text behind — because the row and the detail
// already read the author's name, and the label is cleared so the hidden
// circle answers to no test lookup the name text has.
func authorAvatar(c *ui.Context, themes *authorAvatarThemes, name string, size float32) {
	ui.Themed(c, themes.theme(c.Theme(), size)).
		Background(ui.Transparent).
		Shrink(0).
		Children(func() {
			ui.Avatar(c, name, nil).Label("").AccessHidden(true)
		})
}

// authorCell draws the author column of one commit row: the initials
// circle left of the name, in the name's own color and size. The slot of
// the circle stays in place for authors without initials — empty names,
// punctuation — so the columns of the rows stay aligned, but nothing
// paints in it. emphasized rows pass their on-accent muted color; the
// circle's own hue does not change.
func (a *app) authorCell(c *ui.Context, name string, color ui.Color) {
	ui.Row(c).Gap(authorAvatarCellGap).AlignItems(ui.Center).Shrink(0).Children(func() {
		if authorHasInitials(name) {
			authorAvatar(c, &a.authorAvatars().themes, name, authorAvatarRowSize)
		} else {
			ui.Box(c).Width(authorAvatarRowSize).Height(authorAvatarRowSize).Shrink(0)
		}
		ui.Text(c, name).FontSize(11.5).TextColor(color).SingleLine().Width(authorNameWidth).Shrink(0).Ellipsis("…")
	})
}

// authorDetailAvatar draws the initials circle of the commit detail's
// Author row, larger than the rows' where the line stands alone, and
// nothing for a name without initials.
func (a *app) authorDetailAvatar(c *ui.Context, name string) {
	if authorHasInitials(name) {
		authorAvatar(c, &a.authorAvatars().themes, name, authorAvatarDetailSize)
	}
}
