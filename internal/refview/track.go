package refview

import (
	"fmt"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// AheadBehindText is the arrow count text of a branch or a submodule state:
// ↓M for the behind count, ↑N for the ahead one, each only when it is not
// zero, behind first. Both zero — or level — reads as nothing.
func AheadBehindText(ahead, behind int) string {
	arrows := ""
	if behind > 0 {
		arrows += fmt.Sprintf("↓%d", behind)
	}
	if ahead > 0 {
		if arrows != "" {
			arrows += " "
		}
		arrows += fmt.Sprintf("↑%d", ahead)
	}
	return arrows
}

// branchTrackTip is what the count of a local branch tells on hover and to
// assistive technology: the upstream's name with the counts in words, the
// ahead count first, a zero count left out. It is built only for a branch
// whose count text is not empty, so at least one side always reads.
func branchTrackTip(br git.Branch) string {
	var parts []string
	if br.Ahead > 0 {
		parts = append(parts, fmt.Sprintf("%d ahead", br.Ahead))
	}
	if br.Behind > 0 {
		parts = append(parts, fmt.Sprintf("%d behind", br.Behind))
	}
	return br.Upstream + ": " + strings.Join(parts, ", ")
}

// branchTrackGoneTip is what the gone-upstream icon tells on hover and to
// assistive technology. The upstream's short name survives the deletion —
// it is the branch's own configuration — but a configuration without one
// reads without it.
func branchTrackGoneTip(br git.Branch) string {
	if br.Upstream == "" {
		return "The upstream branch is gone"
	}
	return "Upstream " + br.Upstream + " is gone"
}

// BranchTrack is the upstream marker of one local branch row: the
// count text and what it tells, or — when the upstream is gone — the icon's
// telling with gone set. A branch without an upstream, in step with it, or
// with an empty count carries no marker. A gone upstream shows the icon
// alone, never a count.
func BranchTrack(br git.Branch) (text, tip string, gone bool) {
	if br.Gone {
		return "", branchTrackGoneTip(br), true
	}
	if br.Upstream == "" {
		return "", "", false
	}
	text = AheadBehindText(br.Ahead, br.Behind)
	if text == "" {
		return "", "", false
	}
	return text, branchTrackTip(br), false
}
