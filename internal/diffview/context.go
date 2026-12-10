package diffview

import "fmt"

// entireFileContext is the context count entire-file diffs pass to git, as
// -U: large enough that one hunk covers any file the size cap lets through.
const entireFileContext = 1 << 20

// ContextTiers are the context line counts the stepper buttons walk
// through: none, few, the default, and progressively wider readings of a
// change in its surroundings.
var ContextTiers = []int{0, 1, 3, 5, 10, 25}

// GitContext maps a request's entire-file and context line choices to the
// context count of git.DiffOptions: a count covering the whole file, the
// chosen number of lines, or none for a zero choice, as git diff -U0.
func GitContext(req Request) int {
	if req.EntireFile {
		return entireFileContext
	}
	if req.ContextLines == 0 {
		return -1
	}
	return req.ContextLines
}

// ContextStep returns the tier next below or above cur. The bool is
// false at the ladder's ends, where the matching button disables. A count
// between tiers steps onto the nearest tier in the direction taken, so a
// store written by hand still lands back on the ladder.
func ContextStep(cur int, up bool) (int, bool) {
	if up {
		for _, tier := range ContextTiers {
			if tier > cur {
				return tier, true
			}
		}
		return cur, false
	}
	for i := len(ContextTiers) - 1; i >= 0; i-- {
		if ContextTiers[i] < cur {
			return ContextTiers[i], true
		}
	}
	return cur, false
}

// ContextLessTooltip is the Decrease Context Lines button's tooltip:
// what it does while it can be clicked, or why it cannot — the entire file
// shows whatever the context count is, and no fewer unchanged lines than
// none exist.
func ContextLessTooltip(entire, canLess bool) string {
	switch {
	case entire:
		return "Turn off Show Entire File to change the context lines"
	case !canLess:
		return "Already showing no unchanged lines around changes"
	}
	return "Show fewer unchanged lines around changes"
}

// ContextMoreTooltip is the Increase Context Lines button's tooltip:
// what it does while it can be clicked, or why it cannot — the entire file
// shows whatever the context count is, and the widest tier is the most the
// stepper offers.
func ContextMoreTooltip(entire, canMore bool) string {
	switch {
	case entire:
		return "Turn off Show Entire File to change the context lines"
	case !canMore:
		return fmt.Sprintf("Already showing the most unchanged lines (%d) around changes", ContextTiers[len(ContextTiers)-1])
	}
	return "Show more unchanged lines around changes"
}
