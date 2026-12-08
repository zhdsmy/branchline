package app

import "strings"

// historyBranchShortName is the display name of a full branch reference:
// refs/heads/feat reads feat and refs/remotes/origin/feat reads origin/feat.
// A reference carrying neither prefix shows as written.
func historyBranchShortName(ref string) string {
	if name, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return name
	}
	if name, ok := strings.CutPrefix(ref, "refs/remotes/"); ok {
		return name
	}
	return ref
}
