package app

import (
	"errors"

	"github.com/zhdsmy/branchline/internal/deeplink"
	"github.com/zhdsmy/branchline/internal/git"
)

// deepLinkRouter receives the URLs the operating system hands the
// application and passes them to the app once it exists: the URL the app was
// launched with can arrive before WhenReady finishes building mainApp, so
// the router holds early links in order and flushes them when start runs.
// Everything runs on the UI thread — the native event, WhenReady, and the
// flush — so the queue needs no lock.
type deepLinkRouter struct {
	app     *app
	pending []string
}

// receive handles a link immediately once the app exists and queues it in
// arrival order before that.
func (r *deepLinkRouter) receive(raw string) {
	if r.app != nil {
		r.app.openDeepLink(raw)
		return
	}
	r.pending = append(r.pending, raw)
}

// start binds the router to the now-built app and processes the queued links
// in arrival order. Because no frame is built between the links of a flush,
// openDeepLink cannot rely on the frame-written dialogOpen alone for this
// sequence; its own clone dialog check covers the gap.
func (r *deepLinkRouter) start(a *app) {
	r.app = a
	pending := r.pending
	r.pending = nil
	for _, raw := range pending {
		a.openDeepLink(raw)
	}
}

// openDeepLink handles one branchline link as a native event: like a Dock
// menu choice it arrives outside the window's input, so nothing builds a
// frame for it — the redraw at the end is what makes the change show. The
// window always comes forward; what else happens depends on the moment. A
// dialog of any kind already open — including the Clone dialog mid-clone —
// is left exactly as it is, and the answer is only a toast. Whatever the
// link carries, handling it never runs a clone or any git command: the most
// a valid link does is prefill the dialog, and the user clones by clicking.
func (a *app) openDeepLink(raw string) {
	a.showMainWindow()
	// dialogOpen is the last built frame's count; the clone dialog check
	// beside it is not redundant: the startup flush handles several links
	// back to back with no frame in between, and the second one must meet
	// the dialog the first opened rather than replace its prefill.
	if a.dialogOpen || a.cloneUI().open {
		a.toast = "Close the open dialog, then open the link again."
	} else if addr, err := deeplink.ParseClone(raw); err != nil {
		if errors.Is(err, deeplink.ErrNotSupported) {
			a.toast = "This link is not supported."
		} else {
			a.toast = "Links can only clone https or ssh URLs."
		}
	} else {
		a.showCloneDialog()
		st := a.cloneUI()
		st.url = addr
		// The name fills in exactly as typing the address into the dialog
		// would: derived from the URL until the user edits it by hand.
		st.name = git.RepoNameFromURL(addr)
	}
	a.redraw()
}
