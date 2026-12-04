package app

import (
	"fmt"
	"image"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The tests of the author avatar cell: the initials circle every commit row
// of the History page, the file history and the search results carries left
// of the author name, the one in the commit detail's Author row, the
// accessibility tree they must stay out of, and the empty-author rows that
// must not paint one.

// authorCommit is one commit of an author fixture: the author identity the
// fast-import stream writes — fast-import accepts even an empty name, which
// git commit refuses — the file it rewrites and its subject.
type authorCommit struct {
	author  string
	email   string
	subject string
}

// fastImportAuthors chains len(commits) commits on refs/heads/main in one
// fast-import stream, commit i rewriting f.txt, so every commit carries the
// author identity the test asks for.
func fastImportAuthors(t *testing.T, repo *gitRepoFixture, commits []authorCommit) {
	t.Helper()
	var b strings.Builder
	for i, cm := range commits {
		fmt.Fprintf(&b, "commit refs/heads/main\nmark :%d\n", i+1)
		fmt.Fprintf(&b, "author %s <%s> %d +0000\n", cm.author, cm.email, 1700000000+i)
		fmt.Fprintf(&b, "committer Branchline Test <test@branchline.local> %d +0000\n", 1700000000+i)
		fmt.Fprintf(&b, "data %d\n%s\n", len(cm.subject), cm.subject)
		if i > 0 {
			fmt.Fprintf(&b, "from :%d\n", i)
		}
		content := fmt.Sprintf("content %d\n", i)
		fmt.Fprintf(&b, "M 100644 inline f.txt\ndata %d\n%s\n", len(content), content)
	}
	cmd := exec.Command("git", "fast-import", "--quiet")
	cmd.Dir = repo.Path()
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
	)
	cmd.Stdin = strings.NewReader(b.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git fast-import: %v\n%s", err, out)
	}
}

// authorAvatarFixture is the shared four-commit fixture of the row tests:
// a two-word name, a single word, a non-ASCII name and an empty author, in
// commit order, so the history reads the empty author first.
func authorAvatarFixture(t *testing.T, name string) *gitRepoFixture {
	t.Helper()
	repo := newGitRepo(t, name)
	fastImportAuthors(t, repo, []authorCommit{
		{author: "Ada Lovelace", email: "ada@branchline.test", subject: "ada commit"},
		{author: "Madonna", email: "madonna@branchline.test", subject: "madonna commit"},
		{author: "张三", email: "zhangsan@branchline.test", subject: "cjk commit"},
		{author: "", email: "nobody@branchline.test", subject: "empty author commit"},
	})
	return repo
}

// authorFixtureHashes returns the hashes of the fixture's commits by their
// subjects, read back from the log.
func authorFixtureHashes(t *testing.T, repo *gitRepoFixture) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(repo.Git("log", "--format=%H %s")), "\n") {
		hash, subject, _ := strings.Cut(line, " ")
		out[subject] = hash
	}
	return out
}

// findText is Tester.Find with a failure message that names the text.
func findText(t *testing.T, tt *ui.Tester, s string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(s)
	if !ok {
		t.Fatalf("no element shows %q; texts=%q", s, tt.Texts())
	}
	return r
}

// assertAuthorAvatar proves the avatar of one author inside one rendered
// commit row: the initials text sits left of the author's name text and
// inside the row vertically, and its size stays inside the 16 DIP circle —
// a font that was never scaled down with the circle fills the circle's
// height almost completely, so the height ratio is the clipping probe the
// shrink-only-the-box variant fails.
func assertAuthorAvatar(t *testing.T, tt *ui.Tester, rowLabel, author, initials string) {
	t.Helper()
	row, ok := tt.Access(rowLabel)
	if !ok {
		t.Fatalf("no row %q; texts=%q", rowLabel, tt.Texts())
	}
	ini := findText(t, tt, initials)
	name := findText(t, tt, author)

	if ini.X+ini.W > name.X+0.5 {
		t.Errorf("%s: initials %+v do not sit left of the name %+v", rowLabel, ini, name)
	}
	rowMid := row.Bounds.Y + row.Bounds.H/2
	iniMid := ini.Y + ini.H/2
	if iniMid < rowMid-4 || iniMid > rowMid+4 {
		t.Errorf("%s: initials center %.2f not centered on the row center %.2f (ini %+v row %+v)", rowLabel, iniMid, rowMid, ini, row.Bounds)
	}
	if ini.Y < row.Bounds.Y-0.5 || ini.Y+ini.H > row.Bounds.Y+row.Bounds.H+0.5 {
		t.Errorf("%s: initials %+v escape the row %+v", rowLabel, ini, row.Bounds)
	}
	// The 16 DIP circle carries initials of font size circle×0.4 once the
	// theme font scaled with it; an unscaled font fills almost the whole
	// circle height and clips. Widths vary with the glyphs, so the height
	// ratio is the check, with the width as a loose second.
	if ini.H > 16*0.65 {
		t.Errorf("%s: initials height %.2f fills over 65%% of the 16 DIP circle — the font was not scaled with it", rowLabel, ini.H)
	}
	if ini.W > 16*0.95 {
		t.Errorf("%s: initials width %.2f fills over 95%% of the 16 DIP circle — the font was not scaled with it", rowLabel, ini.W)
	}
}

// saturatedPixels counts the pixels of the image in the rectangle whose
// color spreads over more than 40 of 255 between the strongest and the
// weakest channel — the hue a name's avatar picks from its hash, where the
// gray and white of text, hairlines and row backgrounds never reach.
func saturatedPixels(img *image.RGBA, x0, y0, x1, y1 int) int {
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			hi := max(max(r>>8, g>>8), b>>8)
			lo := min(min(r>>8, g>>8), b>>8)
			if hi-lo > 40 {
				count++
			}
		}
	}
	return count
}

// avatarSlotPixelCount counts the saturated pixels of the avatar slot of the
// commit row labeled rowLabel: the band ending where the row's short hash
// column starts, at the row's vertical middle. A row whose author carries a
// name shows the colored circle there; an empty author's row must not.
func avatarSlotPixelCount(t *testing.T, tt *ui.Tester, rowLabel, hashShort string) int {
	t.Helper()
	row, ok := tt.Access(rowLabel)
	if !ok {
		t.Fatalf("no row %q; texts=%q", rowLabel, tt.Texts())
	}
	hash := findText(t, tt, hashShort)
	img := tt.Image()
	x1 := int(hash.X) - 4
	x0 := x1 - 140
	if x0 < int(row.Bounds.X) {
		x0 = int(row.Bounds.X)
	}
	ymid := int(row.Bounds.Y + row.Bounds.H/2)
	return saturatedPixels(img, x0, ymid-6, x1, ymid+6)
}

// Commit rows of the History page carry the author's initials avatar left of
// the name: two-word names read as two letters, a single word as one, a
// non-ASCII name keeps its first character, and the rows paint the colored
// circle — except the empty author's, which paints none while the row shows
// as usual.
func TestAuthorAvatarHistoryRows(t *testing.T) {
	repo := authorAvatarFixture(t, "avatar-hist")
	hashes := authorFixtureHashes(t, repo)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	assertAuthorAvatar(t, h.ui, commitRowLabel(hashes["ada commit"], "ada commit"), "Ada Lovelace", "AL")
	assertAuthorAvatar(t, h.ui, commitRowLabel(hashes["madonna commit"], "madonna commit"), "Madonna", "M")
	assertAuthorAvatar(t, h.ui, commitRowLabel(hashes["cjk commit"], "cjk commit"), "张三", "张")

	// The empty author's row shows like the others — same labels, hash and
	// date, with columns staying aligned — but paints no colored circle in the
	// avatar slot, where the named authors' rows do.
	emptyRow := commitRowLabel(hashes["empty author commit"], "empty author commit")
	if got := avatarSlotPixelCount(t, h.ui, emptyRow, short7(hashes["empty author commit"])); got != 0 {
		t.Errorf("empty author row paints %d saturated pixels in the avatar slot, want none", got)
	}
	if got := avatarSlotPixelCount(t, h.ui, commitRowLabel(hashes["ada commit"], "ada commit"), short7(hashes["ada commit"])); got == 0 {
		t.Error("the ada commit row paints no saturated pixels in the avatar slot, want the avatar's hue")
	}
	emptyHash := findText(t, h.ui, short7(hashes["empty author commit"]))
	adaHash := findText(t, h.ui, short7(hashes["ada commit"]))
	if emptyHash.X < adaHash.X-0.5 || emptyHash.X > adaHash.X+0.5 {
		t.Errorf("empty author row hash X %.2f misaligned with named row hash X %.2f", emptyHash.X, adaHash.X)
	}
	if !h.ui.HasText("empty author commit") {
		t.Errorf("empty author row missing its subject; texts=%q", h.ui.Texts())
	}
}

// The File History mode of the file inspector draws the same cell.
func TestAuthorAvatarFileHistoryRows(t *testing.T) {
	repo := authorAvatarFixture(t, "avatar-filehist")
	hashes := authorFixtureHashes(t, repo)
	// fast-import writes no worktree files; reset the index and dirty the
	// file so it shows as an unstaged modification to open the inspector
	// from.
	repo.Git("reset")
	repo.WriteFile("f.txt", "content 3\ndirty\n")

	h := openChangesHarness(t, repo)
	chooseFileMenuItem(t, h, "Unstaged f.txt", "File History…")
	h.drain()

	st := h.app.fileInspectorUI()
	if !st.open || len(st.histCommits) != 4 {
		t.Fatalf("file history open=%v commits=%d, want 4", st.open, len(st.histCommits))
	}
	assertAuthorAvatar(t, h.ui, fileCommitRowLabel(hashes["ada commit"], "ada commit"), "Ada Lovelace", "AL")
	assertAuthorAvatar(t, h.ui, fileCommitRowLabel(hashes["madonna commit"], "madonna commit"), "Madonna", "M")
	assertAuthorAvatar(t, h.ui, fileCommitRowLabel(hashes["cjk commit"], "cjk commit"), "张三", "张")
}

// The commit rows of the search results draw the same cell.
func TestAuthorAvatarSearchRows(t *testing.T) {
	repo := authorAvatarFixture(t, "avatar-search")
	hashes := authorFixtureHashes(t, repo)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openSearchView(t, h)
	submitSearchQuery(t, h, "commit")

	st := searchState(h)
	if len(st.results) != 4 {
		t.Fatalf("search results = %q, want the four commits", searchResultSubjects(st))
	}
	assertAuthorAvatar(t, h.ui, searchRowLabel(hashes["ada commit"], "ada commit"), "Ada Lovelace", "AL")
	assertAuthorAvatar(t, h.ui, searchRowLabel(hashes["madonna commit"], "madonna commit"), "Madonna", "M")
	assertAuthorAvatar(t, h.ui, searchRowLabel(hashes["cjk commit"], "cjk commit"), "张三", "张")
}

// assertDetailAvatar proves the avatar of the commit detail's Author row
// without relying on the initials text frame, which the always-mounted
// selected list row collides with: the detail is the only place the author
// text carries the email, so its frame is unique, and the colored circle of
// the avatar must sit in the slot immediately left of it — where the pixels
// of the window are saturated with the name's hue — and the initials of the
// author must show one more time than the rows alone account for.
func assertDetailAvatar(t *testing.T, tt *ui.Tester, author, email, initials string) {
	t.Helper()
	name := findText(t, tt, author+" <"+email+">")
	img := tt.Image()
	y0 := int(name.Y) - 2
	y1 := int(name.Y+name.H) + 2
	x1 := int(name.X) - 2
	x0 := x1 - 26
	if got := saturatedPixels(img, x0, y0, x1, y1); got == 0 {
		t.Errorf("detail: no saturated pixels in the avatar slot left of %q — the avatar is missing or misplaced", author+" <"+email+">")
	}
	if got := countExactText(tt, initials); got != 2 {
		t.Errorf("detail: the initials %q show %d times, want 2 — the selected row's and the detail's", initials, got)
	}
}

// detailAvatarSlotPixels counts the saturated pixels of the detail's avatar
// slot for the commit detail's Author row, for the empty-author case where
// nothing may paint there.
func detailAvatarSlotPixels(t *testing.T, tt *ui.Tester, authorText string) int {
	t.Helper()
	name := findText(t, tt, authorText)
	img := tt.Image()
	y0 := int(name.Y) - 2
	y1 := int(name.Y+name.H) + 2
	x1 := int(name.X) - 2
	x0 := x1 - 26
	return saturatedPixels(img, x0, y0, x1, y1)
}

// The commit detail's Author row carries the avatar of the shown commit,
// left of the "Name <email>" text, and choosing another commit swaps it:
// the avatar vanishes with an authorless commit and returns with the next
// named one.
func TestAuthorAvatarCommitDetail(t *testing.T) {
	repo := newGitRepo(t, "avatar-detail")
	fastImportAuthors(t, repo, []authorCommit{
		{author: "Ada Lovelace", email: "ada@branchline.test", subject: "ada commit"},
		{author: "", email: "nobody@branchline.test", subject: "empty author commit"},
		{author: "Zoe Zimmer", email: "zoe@branchline.test", subject: "zoe commit"},
	})
	hashes := authorFixtureHashes(t, repo)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	zoe := strings.TrimSpace(repo.Git("rev-parse", "main"))
	clickCommitRow(t, h, zoe, "zoe commit")
	h.drain()
	if d := h.app.historyView.detail; d.Author != "Zoe Zimmer" {
		t.Fatalf("detail author = %q, want Zoe Zimmer", d.Author)
	}
	assertDetailAvatar(t, h.ui, "Zoe Zimmer", "zoe@branchline.test", "ZZ")

	// The empty author's detail shows the row as usual but paints no circle
	// in the avatar slot — the count of Zoe's initials drops back to the one
	// of her list row.
	clickCommitRow(t, h, hashes["empty author commit"], "empty author commit")
	h.drain()
	if d := h.app.historyView.detail; d.Author != "" {
		t.Fatalf("detail author = %q, want empty", d.Author)
	}
	if got := detailAvatarSlotPixels(t, h.ui, " <nobody@branchline.test>"); got != 0 {
		t.Errorf("empty author detail paints %d saturated pixels in the avatar slot, want none", got)
	}
	if got := countExactText(h.ui, "ZZ"); got != 1 {
		t.Errorf("after reselecting, Zoe's initials show %d times, want 1 — only her list row's", got)
	}

	clickCommitRow(t, h, hashes["ada commit"], "ada commit")
	h.drain()
	if d := h.app.historyView.detail; d.Author != "Ada Lovelace" {
		t.Fatalf("detail author after reselecting = %q, want Ada Lovelace", d.Author)
	}
	assertDetailAvatar(t, h.ui, "Ada Lovelace", "ada@branchline.test", "AL")
}

// Neither the rows nor the detail read the avatar to assistive technology:
// no image node appears for any avatar, no node carries the initials, and
// the author name is read exactly once per place it shows — the row reads
// it as text, the detail reads "Name <email>", and the avatars add nothing.
func TestAuthorAvatarAccessibility(t *testing.T) {
	repo := authorAvatarFixture(t, "avatar-a11y")
	hashes := authorFixtureHashes(t, repo)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	// Select a named commit so the commit detail's Author row renders its
	// avatar too and both row and detail avatars are verified in the AX tree.
	clickCommitRow(t, h, hashes["ada commit"], "ada commit")
	h.drain()
	if d := h.app.historyView.detail; d.Author != "Ada Lovelace" {
		t.Fatalf("detail author = %q, want Ada Lovelace", d.Author)
	}

	names := map[string]int{}
	all := h.ui.AccessAll()
	for _, a := range all {
		names[a.Name]++
		for _, initials := range []string{"AL", "张"} {
			if a.Name == initials {
				t.Errorf("the initials %q read to assistive technology at %+v", initials, a.Bounds)
			}
		}
		if a.Role == ui.RoleImage && (a.Name == "AL" || a.Name == "M" || a.Name == "张") {
			t.Errorf("avatar image %q exposed to assistive technology at %+v", a.Name, a.Bounds)
		}
	}
	// "Madonna" is one word, so its initials "M" can collide with the file
	// status badge text, which is why the RoleImage check above guards it
	// while the exact author name counts prove no avatar duplicates a name.
	for _, author := range []string{"Ada Lovelace", "Ada Lovelace <ada@branchline.test>", "Madonna", "张三"} {
		if names[author] != 1 {
			t.Errorf("author %q is named %d times in the accessibility tree, want exactly 1", author, names[author])
		}
	}
	if t.Failed() {
		for _, a := range all {
			t.Logf("role=%v name=%q bounds=%v", a.Role, a.Name, a.Bounds)
		}
	}
}

// The name keeps the width it always had: the cell grows around the avatar
// instead of eating into the name's 110 DIP, so a long name truncates where
// it always did.
func TestAuthorAvatarNameKeepsWidth(t *testing.T) {
	repo := newGitRepo(t, "avatar-width")
	fastImportAuthors(t, repo, []authorCommit{
		{author: "Bartholomew Maximilian Featherstonehaugh", email: "b@branchline.test", subject: "long name commit"},
	})

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	name := findText(t, h.ui, "Bartholomew Maximilian Featherstonehaugh")
	if name.W < 108 {
		t.Errorf("author name width %.2f < 108: the avatar ate into the 110 DIP the name always had", name.W)
	}
}

// The commit detail inside Search results carries the same 20 DIP author
// avatar as History detail and swaps it when choosing another result,
// omitting the circle for an empty author.
func TestAuthorAvatarSearchDetail(t *testing.T) {
	repo := authorAvatarFixture(t, "avatar-search-detail")
	hashes := authorFixtureHashes(t, repo)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openSearchView(t, h)
	submitSearchQuery(t, h, "commit")

	if err := h.ui.Click(searchRowLabel(hashes["ada commit"], "ada commit")); err != nil {
		t.Fatalf("click ada search result: %v", err)
	}
	h.drain()
	if d := searchState(h).detail; d.Author != "Ada Lovelace" {
		t.Fatalf("search detail author = %q, want Ada Lovelace", d.Author)
	}
	assertDetailAvatar(t, h.ui, "Ada Lovelace", "ada@branchline.test", "AL")

	if err := h.ui.Click(searchRowLabel(hashes["empty author commit"], "empty author commit")); err != nil {
		t.Fatalf("click empty author search result: %v", err)
	}
	h.drain()
	if d := searchState(h).detail; d.Author != "" {
		t.Fatalf("search detail author = %q, want empty", d.Author)
	}
	if got := detailAvatarSlotPixels(t, h.ui, " <nobody@branchline.test>"); got != 0 {
		t.Errorf("search empty author detail paints %d saturated pixels in the avatar slot, want none", got)
	}
	if got := countExactText(h.ui, "AL"); got != 1 {
		t.Errorf("after selecting empty author in search, Ada's initials show %d times, want 1", got)
	}

	if err := h.ui.Click(searchRowLabel(hashes["cjk commit"], "cjk commit")); err != nil {
		t.Fatalf("click cjk search result: %v", err)
	}
	h.drain()
	if d := searchState(h).detail; d.Author != "张三" {
		t.Fatalf("search detail author = %q, want 张三", d.Author)
	}
	assertDetailAvatar(t, h.ui, "张三", "zhangsan@branchline.test", "张")
}

// Authors whose names contain only punctuation produce no initials, so
// neither the commit row nor the commit detail paints a bare colored circle,
// while the row columns remain aligned with named commits.
func TestAuthorAvatarPunctuationOnlyNoCircle(t *testing.T) {
	repo := newGitRepo(t, "avatar-punct")
	fastImportAuthors(t, repo, []authorCommit{
		{author: "Ada Lovelace", email: "ada@branchline.test", subject: "named commit"},
		{author: "...", email: "dots@branchline.test", subject: "punct commit"},
	})
	hashes := authorFixtureHashes(t, repo)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	punctRow := commitRowLabel(hashes["punct commit"], "punct commit")
	if got := avatarSlotPixelCount(t, h.ui, punctRow, short7(hashes["punct commit"])); got != 0 {
		t.Errorf("punctuation-only author row paints %d saturated pixels in the avatar slot, want none", got)
	}
	punctHash := findText(t, h.ui, short7(hashes["punct commit"]))
	adaHash := findText(t, h.ui, short7(hashes["named commit"]))
	if punctHash.X < adaHash.X-0.5 || punctHash.X > adaHash.X+0.5 {
		t.Errorf("punctuation-only author row hash X %.2f misaligned with named row hash X %.2f", punctHash.X, adaHash.X)
	}

	clickCommitRow(t, h, hashes["punct commit"], "punct commit")
	h.drain()
	if got := detailAvatarSlotPixels(t, h.ui, "... <dots@branchline.test>"); got != 0 {
		t.Errorf("punctuation-only author detail paints %d saturated pixels in the avatar slot, want none", got)
	}
}

// The avatar theme cache reuses its scaled theme across steady frames and
// recomputes when the base font size, font family or light/dark appearance
// changes, so switching appearance at runtime renders the same avatar as a
// fresh window in the target appearance.
func TestAuthorAvatarThemeCacheAndAppearance(t *testing.T) {
	var cache authorAvatarThemes
	light := ui.LightTheme()
	light.FontSize = 13
	light.Font = "System"

	t1 := cache.theme(light, authorAvatarRowSize)
	if t2 := cache.theme(light, authorAvatarRowSize); t1 != t2 {
		t.Fatal("unchanged base theme allocated a new avatar theme copy")
	}

	otherFont := *light
	otherFont.Font = "Monospace"
	tFont := cache.theme(&otherFont, authorAvatarRowSize)
	if tFont == t1 || tFont.Font != "Monospace" {
		t.Fatalf("changing base Font did not refresh cached avatar theme (got %q)", tFont.Font)
	}

	otherSize := otherFont
	otherSize.FontSize = 15
	tSize := cache.theme(&otherSize, authorAvatarRowSize)
	if tSize == tFont {
		t.Fatal("changing base FontSize did not refresh cached avatar theme")
	}

	dark := ui.DarkTheme()
	dark.FontSize = otherSize.FontSize
	dark.Font = otherSize.Font
	tDark := cache.theme(dark, authorAvatarRowSize)
	if tDark == tSize || !tDark.Dark {
		t.Fatalf("changing base Dark did not refresh cached avatar theme (Dark=%v)", tDark.Dark)
	}

	// Render a History row in light mode, then switch the same app to dark
	// mode and verify the cached theme flips Dark and the avatar renders
	// identically to a fresh dark window.
	repo := authorAvatarFixture(t, "avatar-appearance")
	hashes := authorFixtureHashes(t, repo)

	h := newTestApp(t)
	h.ui.SetDark(false)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, hashes["ada commit"], "ada commit")
	h.drain()

	if cached := h.app.authorAvatars().themes.sizes[authorAvatarRowSize]; cached == nil || cached.Dark {
		t.Fatalf("light mode cached theme Dark=%v, want false", cached != nil && cached.Dark)
	}

	h.ui.SetDark(true)
	h.ui.Frame()
	h.ui.Frame()

	if cached := h.app.authorAvatars().themes.sizes[authorAvatarRowSize]; cached == nil || !cached.Dark {
		t.Fatalf("after switching to dark, cached theme Dark=%v, want true", cached != nil && cached.Dark)
	}

	fresh := newTestApp(t)
	fresh.ui.SetDark(true)
	openHistoryPage(t, fresh, repo.StoreRepo())
	clickCommitRow(t, fresh, hashes["ada commit"], "ada commit")
	fresh.drain()
	fresh.ui.Frame()

	rowSwitched, ok := h.ui.Access(commitRowLabel(hashes["ada commit"], "ada commit"))
	if !ok {
		t.Fatal("missing ada row after switching to dark")
	}
	nameSwitched := findText(t, h.ui, "Ada Lovelace")
	sx := int(nameSwitched.X) - int(authorAvatarCellGap) - int(authorAvatarRowSize)
	sy := int(rowSwitched.Bounds.Y + (rowSwitched.Bounds.H-authorAvatarRowSize)/2)

	rowFresh, ok := fresh.ui.Access(commitRowLabel(hashes["ada commit"], "ada commit"))
	if !ok {
		t.Fatal("missing ada row in fresh dark app")
	}
	nameFresh := findText(t, fresh.ui, "Ada Lovelace")
	fx := int(nameFresh.X) - int(authorAvatarCellGap) - int(authorAvatarRowSize)
	fy := int(rowFresh.Bounds.Y + (rowFresh.Bounds.H-authorAvatarRowSize)/2)

	imgSwitched, imgFresh := h.ui.Image(), fresh.ui.Image()
	diffs := 0
	for dy := 0; dy < int(authorAvatarRowSize); dy++ {
		for dx := 0; dx < int(authorAvatarRowSize); dx++ {
			if imgSwitched.RGBAAt(sx+dx, sy+dy) != imgFresh.RGBAAt(fx+dx, fy+dy) {
				diffs++
			}
		}
	}
	if diffs != 0 {
		t.Errorf("switched light->dark avatar differs from fresh dark avatar by %d pixels", diffs)
	}
}
