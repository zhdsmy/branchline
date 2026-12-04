package app

// Telling same-named repositories apart: the Repository Switcher's rows
// carry the location of a duplicated name, and Quick Launch's item details
// stay distinct.

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/store"
)

// --- same-named repositories ---

// seedDupNameRepos saves two local repositories sharing one name, an SSH
// repository sharing it too, and a local repository with a name of its own,
// in insertion order, through the store the harness opens.
func seedDupNameRepos(t *testing.T, h *testHarness) (first, second, ssh, solo store.Repo) {
	t.Helper()
	firstRepo := newGitRepo(t, "long")
	firstRepo.CommitFile("a.txt", "a\n", "first repo commit")
	secondRepo := newGitRepo(t, "long")
	secondRepo.CommitFile("b.txt", "b\n", "second repo commit")
	soloRepo := newGitRepo(t, "solo")
	soloRepo.CommitFile("s.txt", "s\n", "solo repo commit")

	var err error
	if first, err = h.store.Add(firstRepo.StoreRepo()); err != nil {
		t.Fatalf("add the first long: %v", err)
	}
	if second, err = h.store.Add(secondRepo.StoreRepo()); err != nil {
		t.Fatalf("add the second long: %v", err)
	}
	sshMeta := snapshotSSHRepo(t, "alice@git.example.test:/srv/long", "long")
	if ssh, err = h.store.Add(sshMeta); err != nil {
		t.Fatalf("add the SSH long: %v", err)
	}
	if solo, err = h.store.Add(soloRepo.StoreRepo()); err != nil {
		t.Fatalf("add solo: %v", err)
	}
	return first, second, ssh, solo
}

// Rows of repositories sharing a name cannot be told apart by the name
// alone, so the switcher spells them out: the row's accessible name carries
// the location after the name — local and SSH rows alike — and a local row
// sharing its name shows the location on a second line exactly as an SSH row
// does. A name no other repository carries changes nothing: one line, the
// name alone as the label.
func TestRepoSwitcherDuplicateNamesShowLocation(t *testing.T) {
	h := newTestApp(t)
	first, second, ssh, solo := seedDupNameRepos(t, h)
	h.ui.Frame()

	openSwitcherPopup(t, h)

	firstLabel := first.Name + " — " + first.Location()
	secondLabel := second.Name + " — " + second.Location()
	sshLabel := ssh.Name + " — " + ssh.Location()
	for _, label := range []string{firstLabel, secondLabel, sshLabel} {
		if _, ok := h.ui.AccessByRole(ui.RoleButton, label); !ok {
			t.Fatalf("no row button labeled %q; texts=%q", label, h.ui.Texts())
		}
	}

	// A local row sharing its name is as tall as an SSH row and shows the
	// location on the second line; the uniquely named row keeps its one-line
	// height, its bare name as the label, and renders no location.
	soloInfo, ok := h.ui.AccessByRole(ui.RoleButton, solo.Name)
	if !ok {
		t.Fatalf("no row button labeled %q for the unique repository; texts=%q", solo.Name, h.ui.Texts())
	}
	firstInfo, _ := h.ui.AccessByRole(ui.RoleButton, firstLabel)
	if firstInfo.Bounds.H < 40 {
		t.Fatalf("the duplicated local row is %.1f tall, want the two-line height", firstInfo.Bounds.H)
	}
	if soloInfo.Bounds.H > 34 {
		t.Fatalf("the uniquely named row is %.1f tall, want the one-line height", soloInfo.Bounds.H)
	}
	if !hasExactText(h.ui, first.Location()) {
		t.Fatalf("the first long's location is not rendered; texts=%q", h.ui.Texts())
	}
	if !hasExactText(h.ui, second.Location()) {
		t.Fatalf("the second long's location is not rendered; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText(solo.Location()) {
		t.Fatalf("the uniquely named repository's location rendered although its name is unique; texts=%q", h.ui.Texts())
	}
}

// Quick Launch already answers the same question with the item detail: two
// repositories sharing a name keep distinct details because the detail is
// the location. This test locks that in.
func TestQuickLaunchDuplicateRepoDetailsDiffer(t *testing.T) {
	h := newTestApp(t)
	first, second, _, _ := seedDupNameRepos(t, h)
	h.ui.Frame()

	rig := installMenuBar(h)
	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)

	details := map[string]string{}
	for _, it := range st.items {
		if it.ID == "repo:"+first.ID {
			details["first"] = it.Detail
		}
		if it.ID == "repo:"+second.ID {
			details["second"] = it.Detail
		}
	}
	if details["first"] == "" || details["second"] == "" {
		t.Fatalf("both long items missing from the palette: details %v; items %q", details, quickLaunchTitles(st.items))
	}
	if details["first"] == details["second"] {
		t.Fatalf("the two long items share detail %q: indistinguishable in the palette", details["first"])
	}
	if details["first"] != first.Location() || details["second"] != second.Location() {
		t.Fatalf("item details = %q and %q, want the locations %q and %q", details["first"], details["second"], first.Location(), second.Location())
	}
}

// A switcher populated with same-named two-line local rows sizes its list to
// their real height from the very first open frame so even the bottom row is
// unclipped and clickable without needing a follow-up frame.
func TestRepoSwitcherDuplicateRowClickableOnFirstFrame(t *testing.T) {
	h := newTestApp(t)
	var saved [4]store.Repo
	for i := range saved {
		r := newGitRepo(t, "long")
		r.CommitFile("a.txt", "a\n", "commit")
		var err error
		if saved[i], err = h.store.Add(r.StoreRepo()); err != nil {
			t.Fatalf("add local repo %d: %v", i, err)
		}
	}
	h.ui.Frame()

	// Open the switcher with a single click and no extra Frame() call so the
	// assertion exercises the exact first frame the popup renders.
	if err := h.ui.Click("Repository Switcher"); err != nil {
		t.Fatalf("open Repository Switcher: %v; texts=%q", err, h.ui.Texts())
	}
	for i, r := range saved {
		lbl := r.Name + " — " + r.Location()
		info, ok := h.ui.AccessByRole(ui.RoleButton, lbl)
		if !ok {
			t.Fatalf("first frame missing row %d (%q); texts=%q", i, lbl, h.ui.Texts())
		}
		if info.Offscreen || info.Bounds.H < 40 {
			t.Fatalf("first frame clipped row %d (%q): offscreen=%v bounds=%+v", i, lbl, info.Offscreen, info.Bounds)
		}
	}
	// saved[0] was added earliest and sits at the bottom of the list.
	bottomLabel := saved[0].Name + " — " + saved[0].Location()
	if err := h.ui.Click(bottomLabel); err != nil {
		t.Fatalf("click bottom duplicated row %q on first frame: %v", bottomLabel, err)
	}
	h.drain()
	if got := h.app.activeRepoID(); got != saved[0].ID {
		t.Fatalf("active repository after first-frame click = %q, want %q", got, saved[0].ID)
	}
}

// Same-name counts refresh whenever the repository list changes: adding a
// second repository with the same name turns both into two-line location-tagged
// rows, renaming one clears the duplication, renaming back restores it, and
// removing one returns the survivor to a one-line bare-name row.
func TestRepoSwitcherDuplicateCountsTrackAddRenameRemove(t *testing.T) {
	h := newTestApp(t)
	firstRepo := newGitRepo(t, "long")
	firstRepo.CommitFile("a.txt", "a\n", "first commit")
	secondRepo := newGitRepo(t, "long")
	secondRepo.CommitFile("b.txt", "b\n", "second commit")

	first := h.openRepo(firstRepo.StoreRepo())
	h.drain()

	// Initially unique: one line, bare label, no location rendered.
	openSwitcherPopup(t, h)
	info, ok := h.ui.AccessByRole(ui.RoleButton, "long")
	if !ok {
		t.Fatalf("unique initial row missing bare label \"long\"; texts=%q", h.ui.Texts())
	}
	if info.Bounds.H > 34 {
		t.Fatalf("unique initial row height = %.1f, want one-line height", info.Bounds.H)
	}
	if h.ui.HasText(first.Location()) {
		t.Fatalf("unique initial row rendered location %q", first.Location())
	}

	// Adding a second repository sharing the name updates counts on the next
	// frame while the popup is open.
	second, err := h.store.Add(secondRepo.StoreRepo())
	if err != nil {
		t.Fatalf("add second long: %v", err)
	}
	h.ui.Frame()
	firstDup := first.Name + " — " + first.Location()
	secondDup := second.Name + " — " + second.Location()
	for _, lbl := range []string{firstDup, secondDup} {
		btn, found := h.ui.AccessByRole(ui.RoleButton, lbl)
		if !found {
			t.Fatalf("after add: missing duplicated row %q; texts=%q", lbl, h.ui.Texts())
		}
		if btn.Bounds.H < 40 {
			t.Fatalf("after add: duplicated row %q height = %.1f, want two-line height", lbl, btn.Bounds.H)
		}
	}
	if !hasExactText(h.ui, first.Location()) || !hasExactText(h.ui, second.Location()) {
		t.Fatalf("after add: missing location text; texts=%q", h.ui.Texts())
	}

	// Renaming the second repository through the row's context menu makes both
	// names unique again.
	rightClickRepoRow(t, h, secondDup)
	if err := h.ui.ChooseMenuItem("Rename…"); err != nil {
		t.Fatalf("choose Rename…: %v; menu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	h.ui.Type("renamed")
	h.ui.Frame()
	if err := h.ui.Click("Confirm Rename Repository"); err != nil {
		t.Fatalf("confirm rename to unique: %v", err)
	}
	h.ui.Frame()

	openSwitcherPopup(t, h)
	for _, wantName := range []string{"long", "renamed"} {
		btn, found := h.ui.AccessByRole(ui.RoleButton, wantName)
		if !found {
			t.Fatalf("after rename to unique: missing bare label %q; texts=%q", wantName, h.ui.Texts())
		}
		if btn.Bounds.H > 34 {
			t.Fatalf("after rename to unique: row %q height = %.1f, want one-line height", wantName, btn.Bounds.H)
		}
	}
	if h.ui.HasText(first.Location()) || h.ui.HasText(second.Location()) {
		t.Fatalf("after rename to unique: location text still rendered; texts=%q", h.ui.Texts())
	}

	// Renaming back to "long" restores duplication.
	rightClickRepoRow(t, h, "renamed")
	if err := h.ui.ChooseMenuItem("Rename…"); err != nil {
		t.Fatalf("choose Rename… back: %v; menu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	h.ui.Type("long")
	h.ui.Frame()
	if err := h.ui.Click("Confirm Rename Repository"); err != nil {
		t.Fatalf("confirm rename back to duplicate: %v", err)
	}
	h.ui.Frame()

	openSwitcherPopup(t, h)
	if _, found := h.ui.AccessByRole(ui.RoleButton, secondDup); !found {
		t.Fatalf("after rename back to duplicate: missing %q; texts=%q", secondDup, h.ui.Texts())
	}

	// Removing one of the duplicates returns the survivor to a one-line row
	// with its bare name.
	rightClickRepoRow(t, h, secondDup)
	if err := h.ui.ChooseMenuItem("Remove from List"); err != nil {
		t.Fatalf("choose Remove from List: %v; menu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	h.drain()
	if !h.app.reposUI().popupOpen {
		openSwitcherPopup(t, h)
	}
	survivor, found := h.ui.AccessByRole(ui.RoleButton, "long")
	if !found {
		t.Fatalf("after remove: survivor missing bare label \"long\"; texts=%q", h.ui.Texts())
	}
	if survivor.Bounds.H > 34 {
		t.Fatalf("after remove: survivor height = %.1f, want one-line height", survivor.Bounds.H)
	}
	if h.ui.HasText(first.Location()) {
		t.Fatalf("after remove: survivor still rendered location %q", first.Location())
	}
}
