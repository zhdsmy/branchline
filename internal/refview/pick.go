package refview

import "github.com/zhdsmy/branchline/internal/git"

// RefKind is the class of a pickable sidebar reference row.
type RefKind int

const (
	// RefLocalBranch is a local branch row of the Branches section.
	RefLocalBranch RefKind = iota
	// RefRemoteBranch is a tracking branch row of the Remotes section.
	RefRemoteBranch
	// RefTag is a tag row of the Tags section.
	RefTag
)

// PickKey identifies one pickable sidebar row within the selection:
// its reference kind and its name — the short name for local branches and
// tags, the full reference name for remote branches. The zero value never
// identifies a row because reference names are never empty.
type PickKey struct {
	Kind RefKind
	Name string
}

// LocalBranchPickKey is the selection key of one local branch row.
func LocalBranchPickKey(name string) PickKey {
	return PickKey{Kind: RefLocalBranch, Name: name}
}

// RemoteBranchPickKey is the selection key of one remote-tracking branch
// row, keyed by the full reference name so the same short name under another
// remote — or under a remote whose own name holds slashes — is a different
// row.
func RemoteBranchPickKey(fullName string) PickKey {
	return PickKey{Kind: RefRemoteBranch, Name: fullName}
}

// TagPickKey is the selection key of one tag row.
func TagPickKey(name string) PickKey {
	return PickKey{Kind: RefTag, Name: name}
}

// PickKindOf is the kind the selection currently belongs to: the kind
// of its rows while it holds any, the anchor's kind while it is empty — the
// anchor still seeds Cmd-clicks, so it owns the kind too — and false when
// nothing was ever picked.
func PickKindOf(pick map[PickKey]bool, anchor PickKey) (RefKind, bool) {
	for key := range pick {
		return key.Kind, true
	}
	if anchor.Name != "" {
		return anchor.Kind, true
	}
	return 0, false
}

// PickCount is how many keys of the selection still name branches of
// the shown list: rows a refresh dropped are filtered out wherever the
// selection is read, and the multi-select look and menu only apply to the
// survivors. Counting never allocates, so it may run on every painted frame.
func PickCount(pick map[PickKey]bool, ordered []git.Branch) int {
	if len(pick) == 0 {
		return 0
	}
	n := 0
	for _, br := range ordered {
		if pick[LocalBranchPickKey(br.Name)] {
			n++
		}
	}
	return n
}

// RemotePickCount is PickCount for the remote-tracking
// branches of sorted: how many selected keys still name a row the sidebar
// shows.
func RemotePickCount(pick map[PickKey]bool, sorted []git.Branch) int {
	if len(pick) == 0 {
		return 0
	}
	n := 0
	for _, rb := range sorted {
		if pick[RemoteBranchPickKey(rb.FullName)] {
			n++
		}
	}
	return n
}

// TagPickCount is PickCount for the tags of sorted: how many
// selected keys still name a row the sidebar shows.
func TagPickCount(pick map[PickKey]bool, sorted []git.Tag) int {
	if len(pick) == 0 {
		return 0
	}
	n := 0
	for _, tag := range sorted {
		if pick[TagPickKey(tag.Name)] {
			n++
		}
	}
	return n
}

// PickedLocalBranches returns the selected branches still present in
// ordered, in the order the sidebar shows them: the working set of the batch
// menu and of Copy Branch Names. The snapshot drives both, so a branch the
// last refresh dropped can neither be fast-forwarded, deleted, nor copied.
func PickedLocalBranches(pick map[PickKey]bool, ordered []git.Branch) []git.Branch {
	var out []git.Branch
	for _, br := range ordered {
		if pick[LocalBranchPickKey(br.Name)] {
			out = append(out, br)
		}
	}
	return out
}

// PickedRemoteBranches returns the selected remote-tracking branches still
// present in the snapshot, in the order the sidebar shows them: the remotes
// in the snapshot's order, each remote's branches sorted as the settings ask
// — the working set of the batch menu and of Copy Branch Names. Rows a
// refresh dropped can neither be deleted nor copied. It runs from click and
// menu handling only, never from painting.
func PickedRemoteBranches(pick map[PickKey]bool, refs git.Refs, sorted []git.Branch) []git.Branch {
	var out []git.Branch
	for _, rem := range refs.Remotes {
		for _, rb := range sorted {
			if rb.Remote == rem && pick[RemoteBranchPickKey(rb.FullName)] {
				out = append(out, rb)
			}
		}
	}
	return out
}

// PickedTags returns the selected tags still present in sorted, in the order
// the sidebar shows them: the working set of the batch menu and of Copy Tag
// Names, so a tag the last refresh dropped can neither be pushed, deleted,
// nor copied.
func PickedTags(pick map[PickKey]bool, sorted []git.Tag) []git.Tag {
	var out []git.Tag
	for _, tag := range sorted {
		if pick[TagPickKey(tag.Name)] {
			out = append(out, tag)
		}
	}
	return out
}
