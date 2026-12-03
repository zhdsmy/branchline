package app

// Issue tracker links in commit messages: the rules of the open repository
// load in the background when it first opens — the clone-local ones of its
// git directory first, then the shared ones of .issuetracker — and matching
// text in the commit details renders as a link opening the substituted URL.

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/issuelink"
)

// issueLinkReadScope is the sessionRead scope of the rules read.
const issueLinkReadScope = "issue-link-rules"

// issueLinkUIState is the per-app state of the issue tracker links: the
// rules of the open repository, their compiled form, and the cache of split
// results. Every field is owned by the UI thread; the background read
// publishes through sessionRead, which drops the result of a repository
// already switched away from.
type issueLinkUIState struct {
	repoGen uint64

	clone  []git.TrackerRule
	shared []git.TrackerRule
	// version advances on every rule update; the cached split results of an
	// older rule set never answer for the new one.
	version int
	rules   issuelink.Rules
	cache   map[string][]issuelink.Segment
}

// issueLinksUI returns the app's link state, discarding everything of a
// repository the session moved past: the rules belong to the repository
// they were read in, so a switch drops them until the new repository's own
// read lands.
func issueLinksUI(a *app) *issueLinkUIState {
	st := featureState(a, func() *issueLinkUIState {
		return &issueLinkUIState{cache: map[string][]issuelink.Segment{}}
	})
	if gen := a.session.Generation(); st.repoGen != gen {
		*st = issueLinkUIState{repoGen: gen, cache: map[string][]issuelink.Segment{}}
	}
	return st
}

// readIssueLinkRules reads both rule sets of the open repository in the
// background when it first loads: one command per file, run where the
// repository's git runs. A failed read is silent — the details show no
// links, exactly as a repository without rules does.
func (a *app) readIssueLinkRules() {
	type ruleSets struct {
		clone  []git.TrackerRule
		shared []git.TrackerRule
	}
	sessionRead(a.session, issueLinkReadScope, func(repo *git.Repo) (ruleSets, error) {
		var out ruleSets
		if rules, err := repo.TrackerRulesStrict(); err == nil {
			out.clone = rules
		}
		if rules, err := repo.SharedTrackerRules(); err == nil {
			out.shared = rules
		}
		return out, nil
	}, func(res ruleSets, err error) {
		if err != nil {
			return
		}
		issueLinksUI(a).setRules(res.clone, res.shared)
	})
}

// setRules records the rule sets and compiles them: the clone-local rules
// ahead of the shared ones, each source capped at its own fifty usable
// rules. The cache empties so no text answers with the matches of the rules
// it was split with before.
func (st *issueLinkUIState) setRules(clone, shared []git.TrackerRule) {
	st.clone = clone
	st.shared = shared
	st.version++
	st.rules = issuelink.Concat(issuelink.Compile(clone), issuelink.Compile(shared))
	st.cache = map[string][]issuelink.Segment{}
}

// segments splits text by the current rules, cached per version so the
// frame drawing a commit detail matches nothing twice. The cache is
// bounded: filling it resets it rather than growing without end, as the
// detail of one commit is the only text ever split twice.
func (st *issueLinkUIState) segments(text string) []issuelink.Segment {
	if st.rules.Empty() {
		return nil
	}
	key := strconv.Itoa(st.version) + "\x00" + text
	if segs, ok := st.cache[key]; ok {
		return segs
	}
	segs := issuelink.Split(text, st.rules)
	if len(st.cache) >= 512 {
		st.cache = map[string][]issuelink.Segment{}
	}
	st.cache[key] = segs
	return segs
}

// commitMessageText renders one piece of a commit message — its subject or
// its body — linking the text the issue tracker rules match. With no rules,
// or nothing matching, the plain ui.Text of before renders, byte-identical
// in look; the linked form keeps the size, weight and color of the plain
// one for every span that is not a link, and the links carry their full URL
// as the tooltip.
func (a *app) commitMessageText(c *ui.Context, text string, fontSize float32, weight int, color ui.Color) {
	segs := issueLinksUI(a).segments(text)
	if !issuelink.HasLink(segs) {
		if weight != 0 {
			ui.Text(c, text).FontSize(fontSize).FontWeight(weight).TextColor(color)
		} else {
			ui.Text(c, text).FontSize(fontSize).TextColor(color)
		}
		return
	}
	rt := ui.RichText(c).FontSize(fontSize).TextColor(color)
	if weight != 0 {
		rt = rt.FontWeight(weight)
	}
	rt.Children(func() {
		for _, seg := range segs {
			if seg.URL != "" {
				ui.Link(c, seg.Text, seg.URL).Tooltip(seg.URL)
			} else if seg.Text != "" {
				ui.Text(c, seg.Text)
			}
		}
	})
}
