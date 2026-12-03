package app

import (
	"image"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// --- result preview pure function ---

func irPreviewRow(hash, subject, action string) *interactiveRebaseRow {
	return &interactiveRebaseRow{hash: hash, subject: subject, action: action}
}

// The preview compiles the plan rows into the commits the rebase leaves
// behind: every fold chain is one result commit — squashes and fixups folded
// in, drops gone — carrying the chain head's hash, its title or the draft's
// first line, the count of folded members and the reword/edit marks. A drop
// inside a squash chain neither ends the chain nor appears in the result.
func TestInteractiveRebaseResultPreview(t *testing.T) {
	results := func(rows []*interactiveRebaseRow, drafts map[string]string) []interactiveRebaseResult {
		return interactiveRebaseResults(rows, interactiveRebaseFoldChains(rows), drafts)
	}

	t.Run("picks pass through newest first", func(t *testing.T) {
		rows := []*interactiveRebaseRow{
			irPreviewRow("aaaaaaa1", "alpha", "Pick"),
			irPreviewRow("bbbbbbb2", "beta", "Pick"),
		}
		got := results(rows, nil)
		if len(got) != 2 {
			t.Fatalf("results = %+v, want two entries", got)
		}
		if got[0].hash != "bbbbbbb2" || got[1].hash != "aaaaaaa1" {
			t.Fatalf("result order = %q, %q, want newest first", got[0].hash, got[1].hash)
		}
		if got[0].short != "bbbbbbb" || got[0].title != "beta" || got[0].folded != 0 || got[0].reworded || got[0].edit {
			t.Fatalf("pick result = %+v, want the plain row", got[0])
		}
	})

	t.Run("squash and fixup fold into their head", func(t *testing.T) {
		rows := []*interactiveRebaseRow{
			irPreviewRow("aaaaaaa1", "alpha", "Pick"),
			irPreviewRow("bbbbbbb2", "beta", "Squash"),
			irPreviewRow("ccccccc3", "gamma", "Fixup"),
		}
		got := results(rows, nil)
		if len(got) != 1 {
			t.Fatalf("results = %+v, want one folded commit", got)
		}
		if got[0].hash != "aaaaaaa1" || got[0].folded != 2 {
			t.Fatalf("fold result = %+v, want alpha's hash folding 2", got[0])
		}
	})

	t.Run("a drop inside the chain neither breaks nor appears", func(t *testing.T) {
		rows := []*interactiveRebaseRow{
			irPreviewRow("aaaaaaa1", "alpha", "Pick"),
			irPreviewRow("bbbbbbb2", "beta", "Squash"),
			irPreviewRow("ccccccc3", "gamma", "Drop"),
			irPreviewRow("ddddddd4", "delta", "Squash"),
			irPreviewRow("eeeeeee5", "epsilon", "Pick"),
		}
		got := results(rows, nil)
		if len(got) != 2 {
			t.Fatalf("results = %+v, want two commits", got)
		}
		if got[1].hash != "aaaaaaa1" || got[1].folded != 2 {
			t.Fatalf("the chain folding around the drop = %+v, want alpha folding 2", got[1])
		}
		for _, r := range got {
			if r.hash == "ccccccc3" {
				t.Fatalf("the dropped row appears in the result: %+v", got)
			}
		}
		if got[0].hash != "eeeeeee5" {
			t.Fatalf("the pick after the chain = %+v, want epsilon first", got[0])
		}
	})

	t.Run("drops leave no trace", func(t *testing.T) {
		rows := []*interactiveRebaseRow{
			irPreviewRow("aaaaaaa1", "alpha", "Drop"),
			irPreviewRow("bbbbbbb2", "beta", "Pick"),
		}
		got := results(rows, nil)
		if len(got) != 1 || got[0].hash != "bbbbbbb2" {
			t.Fatalf("results with a drop = %+v, want only beta", got)
		}
	})

	t.Run("reword and edit mark the chain head", func(t *testing.T) {
		rows := []*interactiveRebaseRow{
			irPreviewRow("aaaaaaa1", "alpha", "Reword"),
			irPreviewRow("bbbbbbb2", "beta", "Edit"),
			irPreviewRow("ccccccc3", "gamma", "Pick"),
		}
		got := results(rows, nil)
		if len(got) != 3 {
			t.Fatalf("results = %+v, want three commits", got)
		}
		// Newest first: gamma at 0, beta at 1, alpha at 2.
		if !got[2].reworded || got[2].edit {
			t.Fatalf("reword marks = %+v, want reworded only", got[2])
		}
		if got[1].hash != "bbbbbbb2" || !got[1].edit || got[1].reworded {
			t.Fatalf("edit marks = %+v, want edit only", got[1])
		}
		if got[0].reworded || got[0].edit {
			t.Fatalf("the plain pick = %+v, want no marks", got[0])
		}
	})

	t.Run("a draft's first line titles the result", func(t *testing.T) {
		rows := []*interactiveRebaseRow{
			irPreviewRow("aaaaaaa1", "alpha", "Reword"),
			irPreviewRow("bbbbbbb2", "beta", "Pick"),
		}
		drafts := map[string]string{"aaaaaaa1": "rewritten subject\n\nbody text"}
		got := results(rows, drafts)
		if len(got) != 2 || got[1].title != "rewritten subject" {
			t.Fatalf("draft-titled result = %+v, want the draft's first line", got)
		}
		if got[0].title != "beta" {
			t.Fatalf("the undrafted row = %+v, want its own subject", got[0])
		}
	})

	t.Run("fixup alone folds without a squash member", func(t *testing.T) {
		rows := []*interactiveRebaseRow{
			irPreviewRow("aaaaaaa1", "alpha", "Pick"),
			irPreviewRow("bbbbbbb2", "beta", "Fixup"),
		}
		got := results(rows, nil)
		if len(got) != 1 || got[0].folded != 1 {
			t.Fatalf("fixup fold result = %+v, want one commit folding 1", got)
		}
	})
}

// --- result preview UI ---

// assertIRSummary checks the exact text of the result summary line.
func assertIRSummary(t *testing.T, h *testHarness, want string) {
	t.Helper()
	if !hasExactText(h.ui, want) {
		t.Fatalf("result summary missing %q; texts=%q", want, h.ui.Texts())
	}
}

// The summary counts the commits the rebase leaves behind in singular and
// plural, names only the folding and dropping the plan actually carries,
// hides while the plan is invalid, and the same frame that changes an action
// already shows the new numbers.
func TestRebaseInteractiveResultSummary(t *testing.T) {
	repo := newGitRepo(t, "ir-summary")
	repo.CommitFile("base.txt", "base\n", "base commit")
	onto := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	hashes := irLinearFixture(t, repo, "ir one", "ir two", "ir three", "ir four")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openIRDialog(t, h, onto, "base commit")
	drainIRPlan(t, h)

	// The untouched plan keeps every commit: no folded, no dropped.
	assertIRSummary(t, h, "After the rebase: 4 commits.")

	// One squash: the pair collapses to one commit, folded counts one. The
	// frame the action choice lands in already carries the new numbers.
	chooseIRAction(t, h, hashes[3], "Pick", "Squash")
	assertIRSummary(t, h, "After the rebase: 3 commits (1 folded).")
	if hasExactText(h.ui, "After the rebase: 3 commits (1 folded, 1 dropped).") {
		t.Fatal("the summary names a drop the plan does not carry")
	}

	// One drop alongside: both halves of the parenthesis show.
	chooseIRAction(t, h, hashes[0], "Pick", "Drop")
	assertIRSummary(t, h, "After the rebase: 2 commits (1 folded, 1 dropped).")

	// Down to one commit: the count goes singular.
	chooseIRAction(t, h, hashes[1], "Pick", "Drop")
	assertIRSummary(t, h, "After the rebase: 1 commit (1 folded, 2 dropped).")

	// The invalid plan — the squashed row is now the oldest kept commit —
	// hides the summary whole.
	chooseIRActionUp(t, h, hashes[3], "Squash", "Pick")
	chooseIRAction(t, h, hashes[2], "Pick", "Squash")
	if !hasExactText(h.ui, "The oldest kept commit cannot be squash: it has no previous commit to fold into.") {
		t.Fatalf("fixture: fold validation error missing; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Rebase Result"); ok {
		t.Fatalf("result summary rendered while the plan is invalid; texts=%q", h.ui.Texts())
	}
	for _, text := range h.ui.Texts() {
		if strings.HasPrefix(text, "After the rebase:") {
			t.Fatalf("summary text %q rendered while the plan is invalid", text)
		}
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}

// irResultRowBounds returns the bounds of the result preview row of hash in
// the expanded list through its accessible row label.
func irResultRowBounds(t *testing.T, h *testHarness, hash string) ui.Rect {
	t.Helper()
	for _, a := range h.ui.AccessAll() {
		if a.Role != ui.RoleListItem {
			continue
		}
		if strings.HasPrefix(a.Name, "Rebase result "+irShort(hash)) {
			return a.Bounds
		}
	}
	t.Fatalf("result row of %s missing; texts=%q", irShort(hash), h.ui.Texts())
	return ui.Rect{}
}

// Expanding the summary lists the result commits newest first with their
// short hashes, titles and marks — reworded, stops for edit, the folded
// count — and closing and reopening the form starts collapsed again.
func TestRebaseInteractiveResultExpandAndMarks(t *testing.T) {
	repo := newGitRepo(t, "ir-expand")
	repo.CommitFile("base.txt", "base\n", "base commit")
	onto := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	hashes := irMessageFixture(t, repo, "ir one", "ir two", "ir three", "ir four")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openIRDialog(t, h, onto, "base commit")
	drainIRPlan(t, h)

	// ir three squash-folds ir four, ir two rewords, ir one edits: every
	// mark of the result list appears.
	chooseIRAction(t, h, hashes[3], "Pick", "Squash")
	chooseIRAction(t, h, hashes[2], "Pick", "Squash")
	chooseIRAction(t, h, hashes[1], "Pick", "Reword")
	chooseIRAction(t, h, hashes[0], "Pick", "Edit")
	drainIRMessages(t, h)
	assertIRSummary(t, h, "After the rebase: 2 commits (2 folded).")

	// Collapsed by default: the rows render nothing.
	if _, ok := h.ui.AccessByRole(ui.RoleList, "Rebase Result Commits"); ok {
		t.Fatalf("result list rendered while collapsed; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Show Result"); err != nil {
		t.Fatalf("click Show Result: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()

	// Two result rows, newest first: ir two's chain (folding three and four)
	// above ir one's.
	twoChain := irResultRowBounds(t, h, hashes[1])
	oneChain := irResultRowBounds(t, h, hashes[0])
	if twoChain.Y >= oneChain.Y {
		t.Fatalf("the newer result row at y=%v not above the older at y=%v", twoChain.Y, oneChain.Y)
	}
	if !hasExactText(h.ui, "Reworded +2 folded") {
		t.Fatalf("reworded chain marks missing in order; texts=%q", h.ui.Texts())
	}
	if !hasExactText(h.ui, "Stops for edit") {
		t.Fatalf("edit mark missing; texts=%q", h.ui.Texts())
	}
	for _, hash := range []string{hashes[0], hashes[1]} {
		if !hasExactText(h.ui, irShort(hash)) {
			t.Fatalf("short hash of the result row %s missing; texts=%q", irShort(hash), h.ui.Texts())
		}
	}
	// The folded rows leave no rows of their own.
	for _, hash := range []string{hashes[2], hashes[3]} {
		for _, a := range h.ui.AccessAll() {
			if a.Role == ui.RoleListItem && strings.HasPrefix(a.Name, "Rebase result "+irShort(hash)) {
				t.Fatalf("folded row %s has a result row of its own", irShort(hash))
			}
		}
	}
	// The titles come from the chain heads: ir two titles its chain even
	// though ir four is the newest commit folded into it.
	if _, ok := h.ui.AccessByRole(ui.RoleListItem, "Rebase result "+irShort(hashes[1])+" ir two"); !ok {
		t.Fatalf("the reworded chain row is not titled ir two; rows=%q", irResultRowNames(h))
	}

	// Hiding collapses the list again.
	if err := h.ui.Click("Hide Result"); err != nil {
		t.Fatalf("click Hide Result: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if _, ok := h.ui.AccessByRole(ui.RoleList, "Rebase Result Commits"); ok {
		t.Fatalf("result list rendered after Hide Result; texts=%q", h.ui.Texts())
	}

	// Reopening the form starts collapsed: the summary is back, the rows
	// are not, and the toggle reads Show Result.
	if err := h.ui.Click("Show Result"); err != nil {
		t.Fatalf("click Show Result before closing: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
	assertIRDialogClosed(t, h)
	openIRDialog(t, h, onto, "base commit")
	drainIRPlan(t, h)
	if _, ok := h.ui.AccessByRole(ui.RoleList, "Rebase Result Commits"); ok {
		t.Fatalf("result list expanded on the reopened form; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel of the reopened form: %v", err)
	}
	h.ui.Frame()
}

func irResultRowNames(h *testHarness) []string {
	var names []string
	for _, a := range h.ui.AccessAll() {
		if a.Role == ui.RoleListItem && strings.HasPrefix(a.Name, "Rebase result ") {
			names = append(names, a.Name)
		}
	}
	return names
}

// --- message warning ---

func inkTallyIn(img *image.RGBA, r ui.Rect, scale float32) (red, neutral int) {
	px := dipRectToPixels(img, r, scale)
	bg := dominantColor(img, px)
	for y := px.Min.Y; y < px.Max.Y; y++ {
		for x := px.Min.X; x < px.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if maxChannelDiff(c, bg) < 24 {
				continue
			}
			if int(c.R) > int(c.G)+24 && int(c.R) > int(c.B)+24 {
				red++
			} else {
				neutral++
			}
		}
	}
	return red, neutral
}

// assertIRWarningShade samples the pixels of the warning text and reports
// whether they ink in the red of the severe state or the neutral gray of the
// soft one, failing when the dominant ink is the other kind.
func assertIRWarningShade(t *testing.T, h *testHarness, text string, wantRed bool) {
	t.Helper()
	var rect ui.Rect
	found := false
	for _, a := range h.ui.AccessAll() {
		if a.Name == text {
			rect = a.Bounds
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("warning text %q missing; texts=%q", text, h.ui.Texts())
	}
	h.ui.SetDark(false)
	h.ui.Move(2, 2)
	settleFrame(h.ui)
	img := copyImage(h.ui.Image())
	red, neutral := inkTallyIn(img, rect, 1)
	if wantRed {
		if red <= neutral || red == 0 {
			t.Fatalf("warning %q inked red %d / neutral %d, want dominantly red (severe)", text, red, neutral)
		}
	} else {
		if neutral <= red || neutral == 0 {
			t.Fatalf("warning %q inked red %d / neutral %d, want dominantly neutral (soft)", text, red, neutral)
		}
	}
}

func setIRCommitPrefs(t *testing.T, h *testHarness, low, high, guide int) {
	t.Helper()
	cur := h.store.Settings()
	cur.SubjectLow, cur.SubjectLowSaved = low, true
	cur.SubjectHigh, cur.SubjectHighSaved = high, true
	cur.PageGuide = guide
	if err := h.store.SetSettings(cur); err != nil {
		t.Fatalf("save commit prefs: %v", err)
	}
}

func typeIREditorMessage(t *testing.T, h *testHarness, message string) {
	t.Helper()
	replaceIRMessage(t, h, message)
	// The draft sync of replaceIRMessage leaves the form one frame behind;
	// settle so the warning row of exactly this text renders.
	settleFrame(h.ui)
}

// The message editor warns like the commit box: a subject past the soft
// limit inks the quiet gray, past the hard limit the severe red, a saved
// zero turns the limits off, an empty draft warns nothing, and a squash's
// merged message measures its first line as the subject. Nothing of it
// disables Done or the rebase.
func TestRebaseInteractiveMessageWarning(t *testing.T) {
	repo := newGitRepo(t, "ir-msgwarn")
	repo.CommitFile("base.txt", "base\n", "base commit")
	onto := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	hashes := irMessageFixture(t, repo, "ir one", "ir two")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openIRDialog(t, h, onto, "base commit")
	drainIRPlan(t, h)

	setIRCommitPrefs(t, h, 20, 30, 35)
	chooseIRAction(t, h, hashes[1], "Pick", "Reword")
	drainIRMessages(t, h)

	// The original message is well inside every limit: no warning node.
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Rebase Message Warning"); ok {
		t.Fatalf("warning rendered for a message inside the limits; texts=%q", h.ui.Texts())
	}

	// Soft limit: the quiet shade, no hard-limit phrasing.
	typeIREditorMessage(t, h, "1234567890123456789012345")
	if !hasExactText(h.ui, "Subject is 25 characters, past the soft limit of 20.") {
		t.Fatalf("soft-limit warning missing in the editor; texts=%q", h.ui.Texts())
	}
	assertIRWarningShade(t, h, "Subject is 25 characters, past the soft limit of 20.", false)

	// Hard limit: the severe shade.
	typeIREditorMessage(t, h, "12345678901234567890123456789012345")
	if !hasExactText(h.ui, "Subject is 35 characters, past the limit of 30.") {
		t.Fatalf("hard-limit warning missing in the editor; texts=%q", h.ui.Texts())
	}
	assertIRWarningShade(t, h, "Subject is 35 characters, past the limit of 30.", true)

	// The warning never blocks: Done and Rebase stay enabled.
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Done"); !ok || btn.Disabled {
		t.Fatalf("Done with a warning showing = %+v found=%v, want enabled", btn, ok)
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Rebase"); !ok || btn.Disabled {
		t.Fatalf("Rebase with a warning showing = %+v found=%v, want enabled", btn, ok)
	}

	// A description line past the guide warns through the same row.
	typeIREditorMessage(t, h, "short\n\n1234567890123456789012345678901234567890")
	if !hasExactText(h.ui, "A description line is past the 35 character guide.") {
		t.Fatalf("page-guide warning missing in the editor; texts=%q", h.ui.Texts())
	}

	// A blank draft warns nothing — the empty-message validation is the
	// form's own error, never the warning row's.
	typeIREditorMessage(t, h, "")
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Rebase Message Warning"); ok {
		t.Fatalf("warning rendered for the empty draft; texts=%q", h.ui.Texts())
	}

	// Saved zeros turn the subject limits off: a subject long past every
	// default warns nothing. The guide alone stays.
	setIRCommitPrefs(t, h, 0, 0, 35)
	typeIREditorMessage(t, h, "1234567890123456789012345678901234567890123456789012345")
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Rebase Message Warning"); ok {
		t.Fatalf("warning rendered with the subject limits off; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Done"); err != nil {
		t.Fatalf("click Done: %v", err)
	}
	h.ui.Frame()

	// A squash chain's merged message measures the first line as the
	// subject: the same long first line warns through the merged draft.
	setIRCommitPrefs(t, h, 20, 30, 35)
	chooseIRActionUp(t, h, hashes[1], "Reword", "Pick")
	chooseIRAction(t, h, hashes[1], "Pick", "Squash")
	drainIRMessages(t, h)
	if err := h.ui.Click("Edit Message " + irShort(hashes[0])); err != nil {
		t.Fatalf("open the squash message editor: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	longFirst := "12345678901234567890123456789012345"
	typeIREditorMessage(t, h, longFirst+"\n\nfolded bodies join here")
	if !hasExactText(h.ui, "Subject is 35 characters, past the limit of 30.") {
		t.Fatalf("squash message first-line warning missing; texts=%q", h.ui.Texts())
	}
	assertIRWarningShade(t, h, "Subject is 35 characters, past the limit of 30.", true)
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}
