package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// A toast must reach assistive technology whether or not a dialog is open:
// the toast is the only answer some actions get, and a screen reader user
// behind a dialog would otherwise never hear it. The access tree the
// Tester reads is the one the platform bridge serves, so finding the toast
// here is finding it where assistive technology looks.

// accessTreeHas reports whether the last frame's accessibility tree holds a
// node whose accessible name contains s.
func accessTreeHas(tt *ui.Tester, s string) bool {
	for _, a := range tt.AccessAll() {
		if strings.Contains(a.Name, s) {
			return true
		}
	}
	return false
}

// accessTreeNames collects the accessible names of the last frame, for
// failure messages that must say what the tree did hold.
func accessTreeNames(tt *ui.Tester) []string {
	var names []string
	for _, a := range tt.AccessAll() {
		if a.Name != "" {
			names = append(names, a.Name)
		}
	}
	return names
}

// With no dialog open the toast of a rejected deep link is in the access
// tree: the control of the dialog case, proving the toast itself is built
// for assistive technology at all.
func TestToastInAccessTreeWithoutDialog(t *testing.T) {
	h := newTestApp(t)
	closeSync(t, h)

	h.app.openDeepLink("other://clone?url=x")
	h.ui.Frame()

	if !h.ui.HasText("This link is not supported.") {
		t.Fatalf("setup: the rejection toast is not on screen; texts=%q", h.ui.Texts())
	}
	if !accessTreeHas(h.ui, "This link is not supported.") {
		t.Fatalf("the toast is missing from the access tree without any dialog; tree names=%q", accessTreeNames(h.ui))
	}
}

// With a dialog open the toast still answers in the access tree: a deep
// link arriving behind the open Clone dialog is answered by the
// close-the-dialog toast alone, and that answer must reach assistive
// technology exactly as it does without the dialog. What is behind the
// dialog is inert and leaves the tree — the Repository Switcher proves the
// modal cut is in effect — so the toast's presence is the toast showing
// above the dialog, never a tree that forgot the dialog is modal.
func TestToastInAccessTreeOverDialog(t *testing.T) {
	h := newTestApp(t)
	closeSync(t, h)

	if !accessTreeHas(h.ui, "Repository Switcher") {
		t.Fatalf("setup: the Repository Switcher is not in the access tree without a dialog; tree names=%q", accessTreeNames(h.ui))
	}
	openCloneDialog(t, h)

	if accessTreeHas(h.ui, "Repository Switcher") {
		t.Fatal("the Repository Switcher behind the open dialog is still in the access tree — the modal cut is not in effect, so the toast check below proves nothing")
	}

	h.app.openDeepLink(cloneDeepLink("https://github.com/owner/incoming-link.git"))
	h.ui.Frame()

	if !h.ui.HasText("Close the open dialog, then open the link again.") {
		t.Fatalf("setup: the close-the-dialog toast is not on screen; texts=%q", h.ui.Texts())
	}
	if !accessTreeHas(h.ui, "Close the open dialog, then open the link again.") {
		t.Fatalf("the toast is missing from the access tree while a dialog is open; tree names=%q", accessTreeNames(h.ui))
	}

	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}
