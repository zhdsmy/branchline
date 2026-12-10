package rebaseplan

import (
	"strings"

	"github.com/zhdsmy/branchline/internal/ops"
)

// FoldChain is one kept commit of the plan and the fold
// chain hanging off it: parent indexes the commit the chain folds into, tail
// the last row of the chain — a squash, a fixup, or the parent itself — and
// squash the indices of its squash members, the only rows whose messages
// join the fold message.
type FoldChain struct {
	Parent int
	Tail   int
	Squash []int
}

// FoldChains groups the form rows oldest-first into fold
// chains, the way the backend's rebaseMessageOwner reads them: a drop row
// neither starts a chain nor breaks one — a squash after a drop still folds
// into the most recent kept commit — and a fixup folds the files of its row
// without joining its message. A squash or fixup on the oldest kept commit
// is an invalid plan the form already refuses; it orphans here.
func FoldChains(rows []*Row) []FoldChain {
	var chains []FoldChain
	for i, row := range rows {
		switch row.Action {
		case "Drop":
			continue
		case "Squash", "Fixup":
			if len(chains) == 0 {
				continue
			}
			c := &chains[len(chains)-1]
			c.Tail = i
			if row.Action == "Squash" {
				c.Squash = append(c.Squash, i)
			}
		default:
			chains = append(chains, FoldChain{Parent: i, Tail: i})
		}
	}
	return chains
}

// MessageTargets collects the chains whose execution needs
// a full commit message: every chain whose parent is Reword, and every chain
// carrying a squash member whose parent is not Edit — an Edit parent's
// message is the user's to write at the stop, so its chain neither reads nor
// compiles one. The result is keyed by the full hash of the chain parent.
func MessageTargets(rows []*Row, chains []FoldChain) map[string]FoldChain {
	targets := map[string]FoldChain{}
	for _, chain := range chains {
		parent := rows[chain.Parent]
		if parent.Action == "Reword" || (len(chain.Squash) > 0 && parent.Action != "Edit") {
			targets[parent.Hash] = chain
		}
	}
	return targets
}

// messageHashes lists the commits whose full original
// messages the chain's default message joins: the parent first, then every
// squash member oldest-to-newest. Fixup members contribute their files only,
// never their messages.
func messageHashes(rows []*Row, chain FoldChain) []string {
	hashes := []string{rows[chain.Parent].Hash}
	for _, i := range chain.Squash {
		hashes = append(hashes, rows[i].Hash)
	}
	return hashes
}

// DefaultMessage composes the chain's default message from
// the original messages of its members: the parent's full message, then each
// squash member's, trimmed and joined by a blank line, exactly as git's own
// squash composition orders them. A missing or failed member reports through
// loading or failed, and the message comes back empty — the caller must not
// use it.
func DefaultMessage(rows []*Row, chain FoldChain, originals map[string]string, failed map[string]bool) (message string, loading, failure bool) {
	var parts []string
	for _, hash := range messageHashes(rows, chain) {
		if failed[hash] {
			return "", false, true
		}
		text, ok := originals[hash]
		if !ok {
			return "", true, false
		}
		parts = append(parts, strings.TrimSpace(text))
	}
	return strings.Join(parts, "\n\n"), false, false
}

// ChainMessage resolves the message one target chain would
// execute with: the user's draft when one exists, else the default composed
// from the originals. Chains with a draft neither load nor fail: their text
// no longer reads the originals at all.
func ChainMessage(rows []*Row, chain FoldChain, drafts, originals map[string]string, failed map[string]bool) (message string, loading, failure bool) {
	parentHash := rows[chain.Parent].Hash
	if draft, ok := drafts[parentHash]; ok {
		return draft, false, false
	}
	return DefaultMessage(rows, chain, originals, failed)
}

// MessagesBlocker surveys every target chain of the current
// rows and reports why the rebase cannot start yet: originals still loading,
// originals whose read failed, or a resolved message that trims to nothing.
// The empty-message validation is the form's own error text, shown next to
// the plan the user edits.
func MessagesBlocker(rows []*Row, targets map[string]FoldChain, drafts, originals map[string]string, failed map[string]bool) (loading, failure bool, validation string) {
	for hash, chain := range targets {
		message, chainLoading, chainFailed := ChainMessage(rows, chain, drafts, originals, failed)
		loading = loading || chainLoading
		failure = failure || chainFailed
		if chainLoading || chainFailed {
			continue
		}
		if strings.TrimSpace(message) == "" {
			validation = "Commit " + ops.IrShort(hash) + " needs a commit message."
		}
	}
	return loading, failure, validation
}

// NeededMessages lists the original messages the target
// chains still need: every member hash of every chain without a custom draft,
// minus what the cache already holds. Failed hashes stay out — re-reading
// them on every render would spin on a persistent failure; the Retry Message
// button forgets the failures first, and its read is this same one, re-run.
func NeededMessages(rows []*Row, targets map[string]FoldChain, drafts, originals map[string]string, failed map[string]bool) []string {
	seen := map[string]bool{}
	var needed []string
	for hash, chain := range targets {
		if _, drafted := drafts[hash]; drafted {
			continue
		}
		for _, member := range messageHashes(rows, chain) {
			if seen[member] {
				continue
			}
			seen[member] = true
			if _, ok := originals[member]; ok {
				continue
			}
			if failed[member] {
				continue
			}
			needed = append(needed, member)
		}
	}
	return needed
}
