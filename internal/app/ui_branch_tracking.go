package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
)

// upstreamRefAndHash finds the full ref and the commit the upstream of a
// local branch names, exactly as the reference list shows it: the
// remote-tracking branch of the same short name first, then a local branch,
// and the default refspec layout as a fallback. The full ref, not the short
// name, is what the fast-forward worker re-reads: rev-parse answers a bare
// origin/feature differently once a local branch of that very name exists,
// which the snapshot's short name never means.
func upstreamRefAndHash(refs git.Refs, upstream string) (ref, hash string) {
	for _, rb := range refs.Remote {
		if rb.Name == upstream {
			return rb.FullName, rb.Hash
		}
	}
	for _, b := range refs.Branches {
		if b.Name == upstream {
			return b.FullName, b.Hash
		}
	}
	if strings.Contains(upstream, "/") {
		return "refs/remotes/" + upstream, ""
	}
	return "refs/heads/" + upstream, ""
}

// branchTrackingMenuItems adds the Fast-Forward item and the Tracking
// submenu to the context menu of a local branch of the sidebar, behind a
// separator. Fast-Forward only exists for a branch whose upstream is still
// there, and disables when the branch is not behind it, has diverged, or any
// write or operation is running: what is not behind cannot fast-forward, and
// a diverged branch never can. Choosing either writes nothing on the spot:
// the click only captures what the user saw, and the background worker
// re-reads the repository before it changes anything.
func (a *app) branchTrackingMenuItems(m *ui.Menu, br git.Branch) {
	snap := a.session.Snapshot()
	busy := a.session.Busy()

	m.Separator()
	if br.Upstream != "" && !br.Gone {
		upstreamRef, upstreamHash := upstreamRefAndHash(snap.Refs, br.Upstream)
		label := "Fast-Forward to '" + br.Upstream + "'"
		disabled := busy || snap.Status.State != "" || br.Behind == 0 || br.Ahead > 0
		if m.Item(label).Disabled(disabled).Chosen() {
			a.fastForwardBranch(br, upstreamRef, upstreamHash)
		}
	}
	m.Submenu("Tracking", func(m *ui.Menu) {
		if m.Item("Remove tracking reference").Disabled(busy || br.Upstream == "").Chosen() {
			a.unsetUpstream(br.Name, br.Upstream)
		}
		if len(snap.Refs.Remote) > 0 {
			m.Separator()
		}
		for _, rb := range snap.Refs.Remote {
			if m.Item(rb.Name).Checked(br.Upstream == rb.Name).Disabled(busy).Chosen() {
				if rb.Name != br.Upstream {
					a.trackBranch(br.Name, rb.Name, br.Upstream)
				}
			}
		}
	})
}

// fastForwardBranch fast-forwards a branch to its upstream through the
// session's write path. Everything the write needs to be safe is captured
// here, on the UI thread, at the values the user saw: the branch's name,
// commit and checkout state, and the upstream's name, ref and commit.
func (a *app) fastForwardBranch(br git.Branch, upstreamRef, upstreamHash string) {
	name, hash, current := br.Name, br.Hash, br.Current
	upstream := br.Upstream
	a.session.Do("Fast-forwarding "+name, func(r *git.Repo) error {
		return ops.FastForwardWithGuard(r, name, hash, current, upstream, upstreamRef, upstreamHash)
	})
}

// trackBranch makes a local branch follow a remote branch through the
// session's write path, and unsetUpstream drops its tracking reference. Both
// capture the upstream the user saw, and both re-read it before writing: a
// tracking setting that changed since the click belongs to someone else's
// decision, never to this one.
func (a *app) trackBranch(branch, upstream, expectedUpstream string) {
	a.session.Do("Tracking "+upstream, func(r *git.Repo) error {
		return ops.TrackBranchWithGuard(r, branch, upstream, expectedUpstream)
	})
}

func (a *app) unsetUpstream(branch, expectedUpstream string) {
	a.session.Do("Removing tracking reference", func(r *git.Repo) error {
		return ops.UnsetUpstreamWithGuard(r, branch, expectedUpstream)
	})
}
