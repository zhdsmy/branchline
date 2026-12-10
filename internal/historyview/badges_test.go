package historyview

import "testing"

// RefBadgeFold folds nothing before a width is measured (avail <= 0), handles
// empty badge lists, and always keeps at least the first badge however narrow
// the column gets.
func TestRefBadgeFoldBounds(t *testing.T) {
	if got := RefBadgeFold(0, 100); got != 0 {
		t.Errorf("RefBadgeFold(0, 100) = %d, want 0", got)
	}
	if got := RefBadgeFold(5, 0); got != 5 {
		t.Errorf("RefBadgeFold(5, 0) = %d, want 5 (unmeasured first frame must not fold)", got)
	}
	if got := RefBadgeFold(5, -10); got != 5 {
		t.Errorf("RefBadgeFold(5, -10) = %d, want 5", got)
	}
	if got := RefBadgeFold(5, 10); got != 1 {
		t.Errorf("RefBadgeFold(5, 10) = %d, want 1 (first badge must always stay)", got)
	}
	if got := RefBadgeFold(5, 50); got != 1 {
		t.Errorf("RefBadgeFold(5, 50) = %d, want 1", got)
	}
	if got := RefBadgeFold(5, 250); got != 5 {
		t.Errorf("RefBadgeFold(5, 250) = %d, want 5 (all minimum widths fit)", got)
	}
}
