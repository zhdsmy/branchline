package git

import (
	"fmt"
	"strings"
)

// StashPatch returns the patch of the stash entry whose commit is named by
// its full object id: the changes of the stash against its first parent —
// worktree and index changes together, the range git stash show -p describes
// — followed by the additions of the files the untracked commit carries
// when the stash was saved with them. Binary files are written as literal
// binary patches, so the result applies back with git apply.
//
// Everything is plumbing: diff-tree never reads the diff configuration of
// the repository, so diff.noprefix, mnemonic prefixes, forced color, an
// external diff program or a textconv cannot change a byte of the output.
// The input is validated as a full hexadecimal object id before git runs,
// so a reflog name, a short id or a dash-prefixed word never reaches a
// command line. A commit that is not shaped like a stash — fewer than two
// parents — is refused.
func (r *Repo) StashPatch(hash string) (string, error) {
	hash = strings.TrimSpace(hash)
	if !isHex(hash) || len(hash) != 40 && len(hash) != 64 {
		return "", fmt.Errorf("a stash patch needs the stash commit object id")
	}
	parents, err := r.stashPatchParents(hash)
	if err != nil {
		return "", err
	}
	if len(parents) < 2 {
		return "", fmt.Errorf("%s is not a stash commit", shortStashHash(hash))
	}
	patch, err := r.run(quick, "diff-tree", "-p", "-r", "-M", "--binary", "--no-commit-id", "--no-ext-diff", "--no-textconv", parents[0], hash, "--")
	if err != nil {
		return "", err
	}
	if len(parents) < 3 {
		return string(patch), nil
	}
	// The untracked commit of the stash is parentless, so its files are all
	// additions against the empty tree — resolved by object format from the
	// resolved untracked parent id, never hardcoded.
	empty, err := r.emptyTreeHash(parents[2])
	if err != nil {
		return "", err
	}
	untracked, err := r.run(quick, "diff-tree", "-p", "-r", "-M", "--binary", "--no-commit-id", "--no-ext-diff", "--no-textconv", empty, parents[2], "--")
	if err != nil {
		return "", err
	}
	return string(patch) + string(untracked), nil
}

// stashPatchParents returns the parents of the commit hash in order, or the
// error of the rev-list read — a missing object fails here already.
func (r *Repo) stashPatchParents(hash string) ([]string, error) {
	out, err := r.run(quick, "rev-list", "-1", "--format=%P", hash)
	if err != nil {
		return nil, err
	}
	// A parentless commit prints an empty %P line, so only the line break
	// framing goes: trimming trailing newlines would eat the empty parent
	// line itself and misread a root commit as unreadable.
	lines := strings.Split(string(out), "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "commit ") {
		return nil, fmt.Errorf("%s is not a commit", shortStashHash(hash))
	}
	if resolved := strings.TrimSpace(strings.TrimPrefix(lines[0], "commit ")); len(resolved) != len(hash) {
		return nil, fmt.Errorf("a stash patch needs the full stash commit object id")
	}
	for _, parent := range strings.Fields(lines[1]) {
		if !isHex(parent) {
			return nil, fmt.Errorf("%s has an unreadable parent", shortStashHash(hash))
		}
	}
	return strings.Fields(lines[1]), nil
}

// StashPatchFileName is the default file name of a stash's exported patch:
// the message slugged exactly as PatchFileName slugs a commit subject, with
// the series number replaced by the stash prefix, such as
// stash-On-main-wip-login.patch.
func StashPatchFileName(message string) string {
	return "stash-" + strings.TrimPrefix(PatchFileName(1, strings.TrimSpace(message)), "0001-")
}
