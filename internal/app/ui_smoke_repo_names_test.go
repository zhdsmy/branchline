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
