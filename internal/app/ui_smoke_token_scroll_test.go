package app

// The visibility of the GitHub token section's errors: the page scrolls an
// error into view once as it appears or changes, and never pulls it back.

import (
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// --- token error visibility ---

// accessByTextPrefix returns the accessibility info of the first element of
// the frame whose accessible name starts with prefix.
func accessByTextPrefix(tt *ui.Tester, prefix string) (ui.AccessInfo, bool) {
	for _, a := range tt.AccessAll() {
		if strings.HasPrefix(a.Name, prefix) {
			return a, true
		}
	}
	return ui.AccessInfo{}, false
}

// enclosingScrollViewport returns the bounds of the largest scroll container
// of the frame whose box holds the point, so an assertion can measure a
// child against the viewport it is clipped to.
func enclosingScrollViewport(t *testing.T, tt *ui.Tester, x, y float32) ui.Rect {
	t.Helper()
	var best ui.Rect
	found := false
	for _, a := range tt.AccessAll() {
		if a.Role != ui.RoleScroll {
			continue
		}
		b := a.Bounds
		if x < b.X || x >= b.X+b.W || y < b.Y || y >= b.Y+b.H {
			continue
		}
		if !found || b.W*b.H > best.W*best.H {
			best = b
			found = true
		}
	}
	if !found {
		t.Fatalf("no scroll container of the frame holds (%v, %v)", x, y)
	}
	return best
}

// settingsNodeVisible reports whether the element renders inside the scroll
// viewport of its page: not offscreen, showing a non-empty box inside the
// container.
func settingsNodeVisible(t *testing.T, tt *ui.Tester, a ui.AccessInfo) bool {
	t.Helper()
	if a.Offscreen || a.Bounds.H <= 0 || a.Bounds.W <= 0 {
		return false
	}
	vp := enclosingScrollViewport(t, tt, a.Bounds.X+a.Bounds.W/2, a.Bounds.Y+a.Bounds.H/2)
	return a.Bounds.Y+a.Bounds.H <= vp.Y+vp.H+0.5 && a.Bounds.Y >= vp.Y-0.5
}

// scrollSettingsToBottom scrolls the Settings window as far down as it goes:
// two wheel deltas far past the longest page, clamped at the content's end.
// dy signs follow the wheel: positive values move the content up, revealing
// what is below, negative ones bring back what is above.
func scrollSettingsToBottom(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for i := 0; i < 2; i++ {
		tt.Scroll(280, 210, 0, 2000)
		tt.Frame()
	}
}

// scrollSettingsToTop scrolls the Settings window all the way back up.
func scrollSettingsToTop(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for i := 0; i < 2; i++ {
		tt.Scroll(280, 210, 0, -2000)
		tt.Frame()
	}
}

// requireSettingsButton returns the accessibility info of the named button,
// failing the test when it is not in the frame.
func requireSettingsButton(t *testing.T, tt *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	btn, ok := tt.AccessByRole(ui.RoleButton, name)
	if !ok {
		t.Fatalf("button %q missing; texts=%q", name, tt.Texts())
	}
	return btn
}

// The error of the GitHub token section scrolls into view in the frame it
// appears or changes: the validation error of a malformed token, and the
// failure the background keychain write reports. Once revealed it stays the
// user's to scroll away from: repaints never pull it back.
func TestGitHubTokenErrorScrolledIntoView(t *testing.T) {
	h := newTestApp(t)
	fake := newFakeSecretStore()
	h.app.secrets = fake
	h.app.githubHostURL = "https://github.com"
	h.app.loadGitHubToken()
	h.drain()

	installSettingsHooks(h)
	h.ui.Key(ui.Cmd, ui.KeyComma)
	h.ui.Frame()
	tt := ui.NewTester(h.app.settingsView, 560, 420)
	tt.Frame()
	clickSettingsTab(t, tt, "Git")
	drainSettings(t, h, tt)

	// At the bottom of the page — where the input and the button are — an
	// error appearing under the button row is beyond the viewport without a
	// scroll: it takes the space below what was the content's end.
	scrollSettingsToBottom(t, tt)
	typeInSettingsField(t, tt, "GitHub personal access token", "ghp_0000 00000000000000000000000000000000")

	btnBefore := requireSettingsButton(t, tt, "Save Token")
	if err := tt.Click("Save Token"); err != nil {
		t.Fatalf("click Save Token: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()

	// The validation error shows and the page scrolled it into view: the
	// button row it sits under moved up, and the error renders inside the
	// scroll viewport.
	errInfo, ok := accessByTextPrefix(tt, "The token cannot contain spaces or line breaks.")
	if !ok {
		t.Fatalf("validation error missing; texts=%q", tt.Texts())
	}
	btnAfter := requireSettingsButton(t, tt, "Save Token")
	if btnAfter.Bounds.Y >= btnBefore.Bounds.Y-1 {
		t.Fatalf("the page did not scroll for the validation error: button y before %v after %v", btnBefore.Bounds.Y, btnAfter.Bounds.Y)
	}
	if !settingsNodeVisible(t, tt, errInfo) {
		t.Fatalf("validation error not inside the scroll viewport: %+v", errInfo)
	}

	// Scrolled away, the error stays away across repaints: the reveal fires
	// once per change, never again for an unchanged error.
	scrollSettingsToTop(t, tt)
	cur, ok := accessByTextPrefix(tt, "The token cannot contain spaces or line breaks.")
	if !ok {
		t.Fatalf("validation error missing after scrolling up; texts=%q", tt.Texts())
	}
	if settingsNodeVisible(t, tt, cur) {
		t.Fatalf("validation error still visible after scrolling to the top: %+v", cur)
	}
	for i := 0; i < 3; i++ {
		tt.Frame()
		cur, ok = accessByTextPrefix(tt, "The token cannot contain spaces or line breaks.")
		if !ok {
			t.Fatalf("validation error text vanished; texts=%q", tt.Texts())
		}
		if settingsNodeVisible(t, tt, cur) {
			t.Fatalf("frame %d pulled the error back into view after the user scrolled away", i)
		}
	}

	// A changed error scrolls again: fixing the draft and hitting a failing
	// keychain replaces the validation error with the write failure. Scrolled
	// to the bottom, the validation error is in view while the valid draft
	// goes in — its clearing already collapses the content — and the failure
	// the write reports lands beyond the viewport without a scroll.
	scrollSettingsToBottom(t, tt)
	typeInSettingsField(t, tt, "GitHub personal access token", githubTestToken)
	fake.saveErr = errors.New("keychain write refused")

	if err := tt.Click("Save Token"); err != nil {
		t.Fatalf("click Save Token for the keychain failure: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	// The validation error cleared with the click, collapsing the content;
	// the write is still in flight, so nothing has scrolled since.
	if tt.HasText("The token cannot contain spaces or line breaks.") {
		t.Fatal("the validation error survived the valid save's start")
	}
	btnCollapsed := requireSettingsButton(t, tt, "Save Token")
	drainSettings(t, h, tt)

	saveErrInfo, ok := accessByTextPrefix(tt, "Could not save the token to the keychain:")
	if !ok {
		t.Fatalf("keychain failure error missing; texts=%q", tt.Texts())
	}
	btnAfter = requireSettingsButton(t, tt, "Save Token")
	if btnAfter.Bounds.Y >= btnCollapsed.Bounds.Y-1 {
		t.Fatalf("the page did not scroll for the keychain failure: button y collapsed %v after %v", btnCollapsed.Bounds.Y, btnAfter.Bounds.Y)
	}
	if !settingsNodeVisible(t, tt, saveErrInfo) {
		t.Fatalf("keychain failure error not inside the scroll viewport: %+v", saveErrInfo)
	}

	// The keychain failure is the user's to scroll away from too.
	scrollSettingsToTop(t, tt)
	cur, ok = accessByTextPrefix(tt, "Could not save the token to the keychain:")
	if !ok {
		t.Fatalf("keychain failure missing after scrolling up; texts=%q", tt.Texts())
	}
	if settingsNodeVisible(t, tt, cur) {
		t.Fatalf("keychain failure still visible after scrolling to the top: %+v", cur)
	}
	for i := 0; i < 3; i++ {
		tt.Frame()
		cur, ok = accessByTextPrefix(tt, "Could not save the token to the keychain:")
		if !ok {
			t.Fatalf("keychain failure text vanished; texts=%q", tt.Texts())
		}
		if settingsNodeVisible(t, tt, cur) {
			t.Fatalf("frame %d pulled the keychain failure back into view after the user scrolled away", i)
		}
	}
}

// Clicking Save Token again with the same invalid draft after scrolling the
// error out of view brings the error back into view even though no empty-error
// frame occurred in between, and scrolling away again still stays away.
func TestGitHubTokenRepeatedErrorRescrollsIntoView(t *testing.T) {
	h := newTestApp(t)
	h.app.secrets = newFakeSecretStore()
	h.app.githubHostURL = "https://github.com"
	h.app.loadGitHubToken()
	h.drain()

	installSettingsHooks(h)
	h.ui.Key(ui.Cmd, ui.KeyComma)
	h.ui.Frame()
	tt := ui.NewTester(h.app.settingsView, 560, 420)
	tt.Frame()
	clickSettingsTab(t, tt, "Git")
	drainSettings(t, h, tt)

	scrollSettingsToBottom(t, tt)
	typeInSettingsField(t, tt, "GitHub personal access token", "ghp_0000 00000000000000000000000000000000")

	if err := tt.Click("Save Token"); err != nil {
		t.Fatalf("first click Save Token: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	errInfo, ok := accessByTextPrefix(tt, "The token cannot contain spaces or line breaks.")
	if !ok || !settingsNodeVisible(t, tt, errInfo) {
		t.Fatalf("validation error not visible after first click: ok=%v info=%+v", ok, errInfo)
	}

	// Scroll up just enough that the error drops below the scroll viewport
	// while Save Token stays clickable near the bottom edge.
	scrolledAway := false
	for i := 0; i < 20; i++ {
		tt.Scroll(280, 210, 0, -10)
		tt.Frame()
		cur, found := accessByTextPrefix(tt, "The token cannot contain spaces or line breaks.")
		if !found {
			t.Fatalf("validation error vanished during scroll step %d; texts=%q", i, tt.Texts())
		}
		if !settingsNodeVisible(t, tt, cur) {
			scrolledAway = true
			break
		}
	}
	if !scrolledAway {
		t.Fatal("could not scroll validation error out of viewport while keeping Save Token reachable")
	}

	// Clicking Save Token a second time records the same error message again
	// with no empty-error frame in between; the error must return to view.
	if err := tt.Click("Save Token"); err != nil {
		t.Fatalf("second click Save Token: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	errInfo, ok = accessByTextPrefix(tt, "The token cannot contain spaces or line breaks.")
	if !ok || !settingsNodeVisible(t, tt, errInfo) {
		t.Fatalf("repeated validation error did not scroll back into view: ok=%v info=%+v", ok, errInfo)
	}

	// Scrolling away after the second reveal is still respected across frames.
	scrollSettingsToTop(t, tt)
	for i := 0; i < 3; i++ {
		tt.Frame()
		cur, found := accessByTextPrefix(tt, "The token cannot contain spaces or line breaks.")
		if !found {
			t.Fatalf("validation error text vanished after second scroll away; texts=%q", tt.Texts())
		}
		if settingsNodeVisible(t, tt, cur) {
			t.Fatalf("frame %d pulled the repeated validation error back into view", i)
		}
	}
}
