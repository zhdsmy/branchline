package app

// Display-independent symbol drawing for the screenshot regression suite.
// Where the host display decides how AppKit rasterizes an SF Symbol — the
// same test build produces different edge pixels when the main screen's
// backing scale changes, as a remote-desktop session does — the screenshot
// override draws every icon's packaged SVG fallback instead. The fallback
// is mygo's own vector rendering: identical on every host, backing scale
// and color profile, and unchanged when a macOS upgrade redraws the system
// symbols. The suite guards layout and color; the shape an icon should
// have is pinned by checking every used symbol name against the system's
// own catalog once per run (screenshotSystemSymbolExists, darwin-only).

import (
	"fmt"
	"image"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/plugins/sfsymbols"
	"github.com/egoist/mygo/ui"
)

// screenshotSymbolReport receives the recorder's findings: *testing.T in
// production use, a collector in the check's own tests. It exposes Errorf
// rather than Fatalf because lockScreenshotEnv registers the parent test's
// *testing.T while scenes paint inside nested t.Run subtests on child
// goroutines, where calling FailNow on a parent T deadlocks testing.tRunner.
type screenshotSymbolReport interface {
	Errorf(format string, args ...any)
}

// screenshotSymbolsRecorder records the SF Symbol names the override draws
// and, on darwin, verifies each name once against the system's symbol
// catalog. A name the system has no symbol for means product code typoed
// it — nothing else notices, since the screenshots now draw the packaged
// fallbacks either way.
type screenshotSymbolsRecorder struct {
	mu           sync.Mutex
	seen         map[string]bool
	nilFallbacks map[string]bool
	rept         screenshotSymbolReport
}

func newScreenshotSymbolsRecorder(rept screenshotSymbolReport) *screenshotSymbolsRecorder {
	return &screenshotSymbolsRecorder{
		seen:         map[string]bool{},
		nilFallbacks: map[string]bool{},
		rept:         rept,
	}
}

// record notes sfName and, the first time it appears, asks the platform
// whether the system has a symbol of that name. Platforms without system
// symbols report nothing checkable and the name is only recorded.
func (rec *screenshotSymbolsRecorder) record(sfName string) {
	rec.mu.Lock()
	seen := rec.seen[sfName]
	if !seen {
		rec.seen[sfName] = true
	}
	rec.mu.Unlock()
	if seen {
		return
	}
	checkable, exists := screenshotSystemSymbolExists(sfName)
	if checkable && !exists {
		rec.rept.Errorf("screenshot symbol %q does not exist in the system SF Symbols catalog", sfName)
	}
}

// recordNilFallback reports once per symbol name when product code reaches
// the screenshot override without a packaged fallback SVG.
func (rec *screenshotSymbolsRecorder) recordNilFallback(sfName string) {
	rec.mu.Lock()
	reported := rec.nilFallbacks[sfName]
	if !reported {
		rec.nilFallbacks[sfName] = true
	}
	rec.mu.Unlock()
	if reported {
		return
	}
	rec.rept.Errorf("symbolIcon %q reached the screenshot override with a nil fallback", sfName)
}

// screenshotFallbackSymbolIcon builds a symbolIcon replacement that paints
// the packaged fallback exactly as upstream paints it when the system has
// no such symbol: the same box, role and label as upstream's Symbol, the
// centered square inside the paint rect, and the SVG in the given color.
// No AppKit call and no sfsymbols rasterization happens, so the pixels do
// not depend on the host display. A nil fallback is a product defect —
// reported via Errorf and skipped rather than silently painting blank — and
// every painted name goes into the recorder.
func screenshotFallbackSymbolIcon(rec *screenshotSymbolsRecorder) func(c *ui.Context, sfName string, fallback *ui.SVG, size float32, color ui.Color) {
	return func(c *ui.Context, sfName string, fallback *ui.SVG, size float32, color ui.Color) {
		if fallback == nil {
			rec.recordNilFallback(sfName)
			return
		}
		e := ui.Box(c).Size(size, size).Shrink(0).Role(ui.RoleImage).Label(sfName)
		e.Draw(func(p *ui.Painter, r ui.Rect) {
			rec.record(sfName)
			side := min(r.W, r.H)
			if side <= 0 {
				return
			}
			box := ui.Rect{X: r.X + (r.W-side)/2, Y: r.Y + (r.H-side)/2, W: side, H: side}
			p.Icon(fallback, box, color)
		})
	}
}

// installScreenshotSymbolFallbacksReporter routes symbolIcon through the
// packaged SVG fallbacks for the duration of the test, recording names
// into a fresh recorder that reports through rept, and restores the
// previous override in cleanup.
func installScreenshotSymbolFallbacksReporter(t *testing.T, rept screenshotSymbolReport) {
	t.Helper()
	previous := symbolIconDrawOverride
	symbolIconDrawOverride = screenshotFallbackSymbolIcon(newScreenshotSymbolsRecorder(rept))
	t.Cleanup(func() { symbolIconDrawOverride = previous })
}

// installScreenshotSymbolFallbacks installs the fallback override with the
// test itself receiving the recorder's findings.
func installScreenshotSymbolFallbacks(t *testing.T) {
	t.Helper()
	installScreenshotSymbolFallbacksReporter(t, t)
}

// renderOpaque renders paint as the children of an opaque w×h DIP window at
// scale and returns the capture, for comparing renderers pixel for pixel.
func renderOpaque(w, h int, scale float32, paint func(c *ui.Context)) *image.RGBA {
	view := func(c *ui.Context) {
		ui.Box(c).Size(float32(w), float32(h)).Shrink(0).Background(ui.Hex("#101010")).Children(func() { paint(c) })
	}
	tt := ui.NewTester(view, w, h)
	tt.SetScale(scale)
	tt.Frame()
	return copyImage(tt.Image())
}

// TestScreenshotSymbolFallbackOverride proves the override makes the real
// symbolIcon entry paint the fallback exactly as upstream paints a missing
// symbol's fallback, that the override lifts in cleanup, and that on darwin
// a typoed symbol name is reported while a real one is not.
func TestScreenshotSymbolFallbackOverride(t *testing.T) {
	renderIcon := func(draw func(c *ui.Context)) *image.RGBA {
		return renderOpaque(64, 64, screenshotScale, func(c *ui.Context) {
			ui.Box(c).Size(64, 64).Shrink(0).Center().Children(func() { draw(c) })
		})
	}
	white := ui.Hex("#ffffff")
	icons := []struct {
		name     string
		size     float32
		fallback *ui.SVG
	}{
		{"clock", 17, fallbackHist},
		{"arrow.triangle.branch", 13, fallbackBr},
	}

	t.Run("symbolIcon paints the fallback as upstream paints a missing symbol", func(t *testing.T) {
		lockScreenshotEnv(t)
		if symbolIconDrawOverride == nil {
			t.Fatal("lockScreenshotEnv did not install the fallback symbolIcon override")
		}
		for _, icon := range icons {
			throughReal := renderIcon(func(c *ui.Context) { symbolIcon(c, icon.name, icon.fallback, icon.size, white) })
			// The reference is upstream's own fallback path: its Symbol
			// element paints the SVG where the system has no such symbol,
			// so the missing name keeps this reference on the fallback in
			// a darwin test host too.
			upstreamFallback := renderIcon(func(c *ui.Context) {
				sfsymbols.Symbol(c, "branchline.nonexistent.symbol").
					Size(icon.size).
					Color(white).
					Weight(sfsymbols.Medium).
					Fallback(icon.fallback)
			})
			if stats, _ := compareScreenshotImages(upstreamFallback, throughReal, 0); stats.DiffPixels != 0 {
				t.Fatalf("%s through symbolIcon differs from the upstream fallback rendering: %d diff pixels", icon.name, stats.DiffPixels)
			}
		}
	})
	if symbolIconDrawOverride != nil {
		t.Fatal("symbolIconDrawOverride leaked past the subtest cleanup")
	}

	t.Run("a typoed symbol name is reported", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skipf("system symbol catalog checks require darwin (current GOOS=%s)", runtime.GOOS)
		}
		rept := &collectSymbolReport{}
		installScreenshotSymbolFallbacksReporter(t, rept)
		typoed := renderIcon(func(c *ui.Context) { symbolIcon(c, "branchline.nonexistent.symbol", fallbackHist, 17, white) })
		if typoed == nil {
			t.Fatal("typoed symbol rendered nothing")
		}
		errs := rept.snapshot()
		if len(errs) != 1 || !strings.Contains(errs[0], "branchline.nonexistent.symbol") {
			t.Fatalf("typoed symbol errors = %q, want one error naming branchline.nonexistent.symbol", errs)
		}

		rept.clear()
		renderIcon(func(c *ui.Context) { symbolIcon(c, "clock", fallbackHist, 17, white) })
		if errs := rept.snapshot(); len(errs) != 0 {
			t.Fatalf("real symbol name clock was reported: %q", errs)
		}
	})
	if symbolIconDrawOverride != nil {
		t.Fatal("symbolIconDrawOverride leaked past the subtest cleanup")
	}

	t.Run("a nil fallback is reported from a subtest without painting", func(t *testing.T) {
		rept := &collectSymbolReport{}
		installScreenshotSymbolFallbacksReporter(t, rept)
		blank := renderIcon(func(c *ui.Context) {})
		var got *image.RGBA
		t.Run("nested", func(t *testing.T) {
			got = renderIcon(func(c *ui.Context) { symbolIcon(c, "clock", nil, 17, white) })
		})
		if stats, _ := compareScreenshotImages(blank, got, 0); stats.DiffPixels != 0 {
			t.Fatalf("nil fallback painted %d pixels instead of skipping", stats.DiffPixels)
		}
		errs := rept.snapshot()
		if len(errs) != 1 || !strings.Contains(errs[0], "clock") {
			t.Fatalf("nil fallback errors = %q, want one error naming clock", errs)
		}
	})
	if symbolIconDrawOverride != nil {
		t.Fatal("symbolIconDrawOverride leaked past the subtest cleanup")
	}
}

// collectSymbolReport gathers the recorder's findings for the name check's
// own test, where a successful report must not fail the run.
type collectSymbolReport struct {
	mu     sync.Mutex
	errors []string
}

func (c *collectSymbolReport) Errorf(format string, args ...any) {
	c.mu.Lock()
	c.errors = append(c.errors, fmt.Sprintf(format, args...))
	c.mu.Unlock()
}

func (c *collectSymbolReport) snapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, len(c.errors))
	copy(out, c.errors)
	return out
}

func (c *collectSymbolReport) clear() {
	c.mu.Lock()
	c.errors = nil
	c.mu.Unlock()
}
