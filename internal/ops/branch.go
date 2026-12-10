package ops

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// refKindName reads the noun and short name a full reference is described
// with in the errors of the create guard: a local branch, a remote-tracking
// branch and a tag are all a "branch" or "tag" of the same short name the
// sidebar rows show, so the message names exactly what the user clicked.
func refKindName(ref string) (noun, short string) {
	switch {
	case strings.HasPrefix(ref, "refs/heads/"):
		return "branch", strings.TrimPrefix(ref, "refs/heads/")
	case strings.HasPrefix(ref, "refs/remotes/"):
		return "branch", strings.TrimPrefix(ref, "refs/remotes/")
	case strings.HasPrefix(ref, "refs/tags/"):
		return "tag", strings.TrimPrefix(ref, "refs/tags/")
	}
	return "reference", ref
}

// CreateBranchFromGuarded re-validates the repository against what the New
// Branch dialog captured before it creates anything: the name must still be
// a legal, unused branch name, the source reference — a branch, a
// remote-tracking branch or a tag — must still exist and point at the exact
// commit the dialog opened with, and for a checked-out create the status
// must be readable, no operation in progress, and HEAD and the current
// branch exactly what the dialog saw. Only then does the branch create run —
// never forced — so a repository that moved on since the click is never
// written from a stale snapshot. When the checkout would overwrite
// uncommitted local work, git itself refuses and the working tree keeps
// every byte; the error reaches the user verbatim.
func CreateBranchFromGuarded(repo *git.Repo, name, sourceRef, expectedOID, expectedHead, expectedCurrent string, checkout bool) error {
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsAny(name, " \t\r\n") || strings.HasSuffix(name, "/") {
		return fmt.Errorf("cannot create branch: invalid branch name %q", name)
	}
	if p := git.RefNameProblem(name); p != "" {
		return fmt.Errorf("cannot create branch: %s", p)
	}
	noun, short := refKindName(sourceRef)
	sourceOID, err := repo.PathHash(sourceRef + "^{commit}")
	if err != nil {
		return fmt.Errorf("cannot create branch: the source %s %s no longer exists; review the repository and try again", noun, short)
	}
	if sourceOID != expectedOID {
		return fmt.Errorf("cannot create branch: the source %s %s moved after the dialog opened; review the repository and try again", noun, short)
	}
	if _, err := repo.PathHash("refs/heads/" + name); err == nil {
		return fmt.Errorf("cannot create branch: a branch named %s already exists", name)
	}
	if checkout {
		st, err := repo.Status()
		if err != nil {
			return fmt.Errorf("cannot create branch: reading the repository state failed: %w", err)
		}
		if st.State != "" {
			return fmt.Errorf("cannot create branch: a %s is in progress; finish or abort it first", st.State)
		}
		if st.Head != expectedHead || st.Branch != expectedCurrent {
			return fmt.Errorf("cannot create branch: HEAD or the current branch changed after the dialog opened; review the repository and try again")
		}
	}
	return repo.CreateBranch(name, expectedOID, checkout)
}

// RenameBranchWithGuard re-validates the repository against what the Rename
// Branch dialog captured before it renames: the new name must still be a
// valid branch name, the old branch must still exist and point at exactly the
// commit the dialog saw, and the new name must still be free. Only then does
// the rename run. Any check failing returns the error without touching a
// single ref — a rename on top of a moved or replaced branch would transplant
// its commits onto a name the user never chose.
func RenameBranchWithGuard(repo *git.Repo, old, expectedHash, name string) error {
	if old == "" {
		return fmt.Errorf("cannot rename: no branch")
	}
	if name == "" {
		return fmt.Errorf("cannot rename %s: no new name", old)
	}
	if problem := ValidateBranchName(name); problem != "" {
		return fmt.Errorf("cannot rename %s: %s", old, problem)
	}
	gotHash, err := repo.PathHash("refs/heads/" + old)
	if err != nil {
		return fmt.Errorf("cannot rename %s: the branch no longer exists: %w", old, err)
	}
	if gotHash != expectedHash {
		return fmt.Errorf("cannot rename %s: the branch moved after the dialog opened; review the repository and try again", old)
	}
	if _, err := repo.PathHash("refs/heads/" + name); err == nil {
		return fmt.Errorf("cannot rename %s: a branch named %s already exists", old, name)
	}
	return repo.RenameBranch(old, name)
}

// ValidateBranchName is the worker-side form of the branch name rules of the
// New Branch dialog: the characters Git forbids in a ref plus the spellings
// the command line would misread — a leading dash parsed as options,
// whitespace splitting into several arguments, a trailing slash meaning a
// directory, never a ref. Empty is not a problem here: the dialogs and the
// guard answer for it themselves.
func ValidateBranchName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if strings.HasPrefix(name, "-") {
		return "name cannot begin with '-'"
	}
	if strings.ContainsAny(name, " \t\r\n") {
		return "name cannot contain whitespace"
	}
	if strings.HasSuffix(name, "/") {
		return "name cannot end with '/'"
	}
	if p := git.RefNameProblem(name); p != "" {
		return p
	}
	return ""
}

// BatchDelTarget is one branch the Delete Branches dialog submitted: the
// name and the commit it pointed at when the dialog opened, and — when the
// remote box was ticked — the upstream to delete along, with the remote and
// branch names the deletion sends and the commit its tracking reference
// pointed at. An unticked box leaves every upstream field empty, so it never
// touches a server.
type BatchDelTarget struct {
	Name     string
	Hash     string
	Upstream string
	UpRemote string
	UpBranch string
	UpHash   string
}

// BatchDeleteWithGuard re-validates the repository against what the Delete
// Branches dialog captured before it deletes: no Git operation may be in
// progress, every checked branch must still exist, still point at the commit
// the dialog saw, and still not be the checked-out branch, and every
// upstream the remote box covers must still have its tracking reference
// pointing at the commit the dialog saw. Any check failing refuses the
// whole batch without touching a single ref — deleting some of the branches
// would lose commits the user never saw listed. Only then does the deletion
// run: the local branches first, then each upstream on its server through
// the same lease-protected delete the remote branches' own dialogs use,
// every step tried and the errors joined — exactly the order the deletion
// had before, so a failing local branch never stops the rest of the batch.
func BatchDeleteWithGuard(repo *git.Repo, targets []BatchDelTarget) error {
	if len(targets) == 0 {
		return fmt.Errorf("cannot delete branches: no branch is checked")
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot delete branches: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot delete branches: a %s is in progress; finish or abort it first", st.State)
	}
	refs, err := repo.Refs()
	if err != nil {
		return fmt.Errorf("cannot delete branches: reading repository references failed: %w", err)
	}
	list := make([]git.RemoveBranchOptions, 0, len(targets))
	for _, t := range targets {
		cur := FindLocalBranch(refs, t.Name)
		switch {
		case cur == nil:
			return fmt.Errorf("cannot delete branches: %s changed after the dialog opened; review the repository and try again", t.Name)
		case cur.Hash != t.Hash:
			return fmt.Errorf("cannot delete branches: %s changed after the dialog opened; review the repository and try again", t.Name)
		case cur.Current:
			return fmt.Errorf("cannot delete branches: %s changed after the dialog opened; review the repository and try again", t.Name)
		}
		list = append(list, git.RemoveBranchOptions{Name: t.Name})
	}
	for _, t := range targets {
		if t.Upstream == "" {
			continue
		}
		gotOID, err := repo.PathHash("refs/remotes/" + t.Upstream + "^{commit}")
		if err != nil || gotOID != t.UpHash {
			return fmt.Errorf("cannot delete branches: the remote branch %s changed after the dialog opened; review the repository and try again", t.Upstream)
		}
	}
	var errs []error
	if err := repo.RemoveBranches(list); err != nil {
		errs = append(errs, err)
	}
	// Two local branches can share one upstream: the server deletion goes
	// out once, or the second push would fail the lease the first consumed.
	deleted := map[string]bool{}
	var failedRemotes []string
	var remoteErrs []error
	anyStale := false
	for _, t := range targets {
		if t.Upstream == "" || deleted[t.Upstream] {
			continue
		}
		deleted[t.Upstream] = true
		if err := DeleteRemoteBranchWithGuard(repo, t.UpRemote, t.UpBranch, t.UpHash); err != nil {
			failedRemotes = append(failedRemotes, t.Upstream)
			if strings.Contains(strings.ToLower(err.Error()), "stale info") {
				anyStale = true
			}
			remoteErrs = append(remoteErrs, fmt.Errorf("%s: %w", t.Upstream, err))
		}
	}
	if len(failedRemotes) > 0 {
		noun := "remote branch"
		if len(failedRemotes) > 1 {
			noun = "remote branches"
		}
		hint := ""
		if anyStale {
			hint = " (the server ref changed or was already deleted; Fetch first and try again)"
		}
		errs = append(errs, fmt.Errorf("failed to delete %s %s%s: %w",
			noun, strings.Join(failedRemotes, ", "), hint, errors.Join(remoteErrs...)))
	}
	return errors.Join(errs...)
}

// CheckoutLocalBranchWithGuard re-validates the repository against what the
// checkout was asked with before it switches anything: the status must be
// readable, no merge, rebase, cherry-pick or revert may be in progress, and
// HEAD and the current branch must still be exactly where the click saw
// them. Only then does the checkout run — plain, so Git itself refuses when
// local changes would be overwritten, without touching the working tree,
// the index or HEAD. The checks run on every attempt, including the retry a
// blocked checkout offers: force is the retry's choice alone and decides
// whether git may discard what is in the way. They matter most on that
// retry: the dialog lists only the files the first attempt named, the user
// answers it possibly long after the click, and a merge started or a HEAD
// moved since — or a status that can no longer be read — must stop the
// forced checkout rather than let it discard what the user never saw.
func CheckoutLocalBranchWithGuard(repo *git.Repo, expectedHead, expectedBranch, name string, force bool) error {
	if name == "" || strings.ContainsAny(name, " \t\r\n\x00") {
		return fmt.Errorf("cannot check out: invalid branch name")
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot check out: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot check out: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot check out: HEAD or the current branch changed; review the repository and try again")
	}
	if force {
		return repo.CheckoutForce(name)
	}
	return repo.Checkout(name)
}

// BranchPullWithGuard re-validates the repository state and live branch refs
// against what the menu captured before pulling: status and refs must both be
// readable, no Git operation may be in progress, HEAD must still sit on the
// same commit of the same checked-out branch, and its upstream must still be
// live and unchanged.
func BranchPullWithGuard(repo *git.Repo, expectedBranch, expectedHead, expectedUpstream string) (string, error) {
	if expectedBranch == "" || expectedHead == "" || expectedUpstream == "" {
		return "", fmt.Errorf("cannot pull: branch target is incomplete")
	}
	st, err := repo.Status()
	if err != nil {
		return "", fmt.Errorf("cannot pull %s: reading the repository state failed: %w", expectedBranch, err)
	}
	if st.State != "" {
		return "", fmt.Errorf("cannot pull %s: a %s is in progress; finish or abort it first", expectedBranch, st.State)
	}
	if st.Branch != expectedBranch || st.Head != expectedHead {
		return "", fmt.Errorf("cannot pull %s: HEAD or the current branch changed after the menu opened; review the repository and try again", expectedBranch)
	}
	refs, err := repo.Refs()
	if err != nil {
		return "", fmt.Errorf("cannot pull %s: reading repository references failed: %w", expectedBranch, err)
	}
	cur := FindLocalBranch(refs, expectedBranch)
	if cur == nil || !cur.Current {
		return "", fmt.Errorf("cannot pull %s: the branch is no longer checked out", expectedBranch)
	}
	if cur.Hash != expectedHead {
		return "", fmt.Errorf("cannot pull %s: HEAD or the current branch changed after the menu opened; review the repository and try again", expectedBranch)
	}
	if cur.Upstream != expectedUpstream || cur.Gone {
		return "", fmt.Errorf("cannot pull %s: upstream changed after the menu opened; review the repository and try again", expectedBranch)
	}
	return repo.PullNote(git.PullOptions{Rebase: false})
}

// FindLocalBranch returns the local branch called name in refs, or nil.
func FindLocalBranch(refs git.Refs, name string) *git.Branch {
	for i := range refs.Branches {
		if refs.Branches[i].Name == name {
			return &refs.Branches[i]
		}
	}
	return nil
}

// FastForwardWithGuard re-reads the repository before moving anything: the
// branch must still point at the commit the user saw, still be checked out
// or not as it was, and its upstream must still resolve to the commit the
// user saw. Anything else means the click's answer is stale and nothing is
// moved. Only then does the fast-forward run: the current branch through a
// fast-forward-only merge, which Git refuses when local changes stand in the
// way, any other branch through an atomic compare-and-update of its ref,
// which refuses again when a checkout in another worktree has it.
func FastForwardWithGuard(r *git.Repo, branch, branchHash string, wasCurrent bool, upstream, upstreamRef, upstreamHash string) error {
	if branchHash == "" || upstreamHash == "" || upstreamRef == "" {
		return fmt.Errorf("cannot fast-forward %s: what it and %s point at is unknown; reload the repository and try again", branch, upstream)
	}
	st, err := r.Status()
	if err != nil {
		return fmt.Errorf("cannot fast-forward %s: reading the repository state failed: %w", branch, err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot fast-forward %s: a %s is in progress; finish or abort it first", branch, st.State)
	}
	gotBranch, err := r.PathHash("refs/heads/" + branch + "^{commit}")
	if err != nil {
		return fmt.Errorf("cannot fast-forward %s: the branch no longer resolves to a commit: %w", branch, err)
	}
	if gotBranch != branchHash {
		return fmt.Errorf("cannot fast-forward %s: the branch moved after the menu item was chosen; review the repository and try again", branch)
	}
	gotUpstreamName, err := r.BranchUpstream(branch)
	if err != nil {
		return fmt.Errorf("cannot fast-forward %s: reading its tracking reference failed: %w", branch, err)
	}
	if gotUpstreamName != upstream {
		return fmt.Errorf("cannot fast-forward %s: its tracking reference changed after the menu item was chosen; review the repository and try again", branch)
	}
	gotUpstream, err := r.PathHash(upstreamRef + "^{commit}")
	if err != nil {
		return fmt.Errorf("cannot fast-forward %s: %s no longer resolves to a commit: %w", branch, upstream, err)
	}
	if gotUpstream != upstreamHash {
		return fmt.Errorf("cannot fast-forward %s: %s moved after the menu item was chosen; review the repository and try again", branch, upstream)
	}
	if (st.Branch == branch) != wasCurrent {
		return fmt.Errorf("cannot fast-forward %s: the checked out branch changed after the menu item was chosen; review the repository and try again", branch)
	}
	if wasCurrent {
		return r.FastForward(upstreamRef)
	}
	return r.FastForwardBranch(branch, branchHash, upstreamHash)
}

// TrackBranchWithGuard sets the upstream of branch, refusing when its
// tracking reference is no longer expectedUpstream.
func TrackBranchWithGuard(r *git.Repo, branch, upstream, expectedUpstream string) error {
	current, err := r.BranchUpstream(branch)
	if err != nil {
		return fmt.Errorf("cannot change the upstream of %s: reading its tracking reference failed: %w", branch, err)
	}
	if current != expectedUpstream {
		return fmt.Errorf("cannot change the upstream of %s: its tracking reference changed after the menu item was chosen; review the repository and try again", branch)
	}
	return r.TrackBranch(branch, upstream)
}

// UnsetUpstreamWithGuard removes the upstream of branch, refusing when its
// tracking reference is no longer expectedUpstream.
func UnsetUpstreamWithGuard(r *git.Repo, branch, expectedUpstream string) error {
	current, err := r.BranchUpstream(branch)
	if err != nil {
		return fmt.Errorf("cannot remove the upstream of %s: reading its tracking reference failed: %w", branch, err)
	}
	if current != expectedUpstream {
		return fmt.Errorf("cannot remove the upstream of %s: its tracking reference changed after the menu item was chosen; review the repository and try again", branch)
	}
	if current == "" {
		return nil
	}
	return r.UnsetUpstream(branch)
}

// CheckoutSyncWithGuard re-validates the repository against what the Checkout
// and Sync dialog captured before it switches anything: no merge, rebase,
// cherry-pick or revert may be in progress, the branch must still exist and
// point at the commit the dialog opened against, and its upstream must still
// be the same live upstream. A fast-forward additionally refuses a branch
// that has commits the upstream does not, since only merge, rebase or reset
// can reconcile those. Any check failing returns the error without touching
// HEAD, the index, the working tree or any ref.
func CheckoutSyncWithGuard(repo *git.Repo, branch, expectHash, upstream string, action git.SyncAction, stash bool) error {
	switch action {
	case git.SyncFastForward, git.SyncMerge, git.SyncRebase, git.SyncReset:
	default:
		return fmt.Errorf("cannot checkout %s: unknown action", branch)
	}
	if branch == "" || upstream == "" || strings.HasPrefix(branch, "-") || strings.ContainsAny(branch, " \t\r\n\x00") || strings.HasPrefix(upstream, "-") || strings.ContainsAny(upstream, "\x00\r\n") {
		return fmt.Errorf("cannot checkout: invalid branch or upstream")
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot checkout %s: reading the repository state failed: %w", branch, err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot checkout %s: a %s is in progress; finish or abort it first", branch, st.State)
	}
	refs, err := repo.Refs()
	if err != nil {
		return fmt.Errorf("cannot checkout %s: reading repository references failed: %w", branch, err)
	}
	br := FindLocalBranch(refs, branch)
	if br == nil || br.Hash != expectHash || br.Upstream != upstream || br.Gone {
		return fmt.Errorf("cannot checkout %s: the branch or its upstream changed after the dialog opened; review the repository and try again", branch)
	}
	if action == git.SyncFastForward {
		ahead, err := repo.CommitsBetween(upstream, branch)
		if err != nil {
			return fmt.Errorf("cannot checkout %s: comparing it with %s failed: %w", branch, upstream, err)
		}
		if ahead > 0 {
			return fmt.Errorf("cannot fast-forward %s: it has commits that %s does not; choose Merge, Rebase or Reset instead", branch, upstream)
		}
	}
	return repo.CheckoutAndSync(branch, upstream, action, stash, false)
}

// RemoteCheckoutWithGuard re-validates the repository against what the
// Checkout Remote Branch dialog captured before it creates or switches
// anything: HEAD and the branch must still be exactly where the dialog saw
// them, the remote branch must still resolve to the commit the user saw, and
// a same-named local branch created since — unless it tracks the remote
// branch itself — refuses the write. Only then does the checkout run: a
// plain switch when the local branch already tracks the remote branch, or a
// new tracking branch otherwise. Any check failing returns the error without
// touching HEAD, the index, the working tree or any ref. The checks run on
// every attempt, including the retry a blocked checkout offers: force is the
// retry's choice alone and decides whether git may discard the local changes
// in the way — without it git itself refuses, nothing forced here.
func RemoteCheckoutWithGuard(repo *git.Repo, remoteBranch, local, expectOID, expectHead, expectBranch string, force bool) error {
	if remoteBranch == "" || strings.HasPrefix(remoteBranch, "-") || strings.ContainsAny(remoteBranch, "\x00\r\n") {
		return fmt.Errorf("cannot checkout: invalid remote branch")
	}
	if local == "" || strings.HasPrefix(local, "-") || strings.HasSuffix(local, "/") || strings.ContainsAny(local, " \t\r\n\x00") {
		return fmt.Errorf("cannot checkout: invalid local branch name")
	}
	if problem := git.RefNameProblem(local); problem != "" {
		return fmt.Errorf("cannot checkout: invalid local branch name")
	}
	if expectOID == "" {
		return fmt.Errorf("cannot checkout: missing expected remote branch commit")
	}
	fullRef := "refs/remotes/" + remoteBranch
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot checkout: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot checkout: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectHead || st.Branch != expectBranch {
		return fmt.Errorf("cannot checkout: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	gotOID, err := repo.PathHash(fullRef + "^{commit}")
	if err != nil {
		return fmt.Errorf("cannot checkout: the remote branch %s no longer resolves to a commit: %w", remoteBranch, err)
	}
	if gotOID != expectOID {
		return fmt.Errorf("cannot checkout: the remote branch %s changed after the dialog opened; review the repository and try again", remoteBranch)
	}
	refs, err := repo.Refs()
	if err != nil {
		return fmt.Errorf("cannot checkout: reading the branches failed: %w", err)
	}
	for _, br := range refs.Branches {
		if br.Name != local {
			continue
		}
		if br.Upstream != remoteBranch {
			return fmt.Errorf("cannot checkout: a branch named %s already exists and does not track %s", local, remoteBranch)
		}
		if force {
			return repo.CheckoutForce(local)
		}
		return repo.Checkout(local)
	}
	return repo.CheckoutRemoteAs(remoteBranch, local, force)
}

// DeleteRemoteBranchWithGuard re-reads the remote branch's tracking
// reference before anything is pushed: when it no longer resolves or no
// longer points at the commit the dialog was opened against, the delete is
// refused and nothing is sent. When it is unchanged, that same commit is the
// lease expectation the delete goes out with, so a branch moved on the
// server after the last fetch is never deleted either — the push fails and
// the server keeps the branch. Push errors are redacted before returning so
// embedded remote URL credentials never reach any error display.
func DeleteRemoteBranchWithGuard(repo *git.Repo, remote, branch, expectOID string) error {
	// The branch name is never an option the push could misread: the
	// deletion names it only inside the full reference refs/heads/<branch>,
	// so a name starting with a dash deletes as any other. The remote name
	// still sits ahead of the refspecs, so a dash-leading one is refused.
	if remote == "" || branch == "" || strings.HasPrefix(remote, "-") || strings.ContainsAny(remote, " \t\r\n\x00") || strings.HasSuffix(branch, "/") || strings.ContainsAny(branch, " \t\r\n\x00") {
		return fmt.Errorf("cannot delete the remote branch: invalid branch")
	}
	if expectOID == "" {
		return fmt.Errorf("cannot delete the remote branch: missing expected commit")
	}
	fullRef := "refs/remotes/" + remote + "/" + branch
	gotOID, err := repo.PathHash(fullRef + "^{commit}")
	if err != nil {
		return fmt.Errorf("cannot delete the remote branch: its tracking reference %s no longer resolves: %w", remote+"/"+branch, err)
	}
	if gotOID != expectOID {
		return fmt.Errorf("cannot delete the remote branch: %s/%s changed after the dialog opened; review the repository and try again", remote, branch)
	}
	if err := repo.DeleteRemoteBranchLease(remote, branch, gotOID); err != nil {
		return errors.New(git.RedactText(err.Error()))
	}
	return nil
}

// RemoteBranchPullWithGuard re-validates the repository against what the Pull
// dialog captured before it pulls anything: no Git operation may be in
// progress, HEAD and the checked-out branch must still be exactly where the
// dialog saw them, and the remote must still exist. Any check failing returns
// the error without touching HEAD, the index, the working tree or any ref.
// Only then does the pull run, merging or rebasing the remote branch into the
// current one. Pull errors are redacted before returning so embedded remote
// URL credentials never reach any error display.
func RemoteBranchPullWithGuard(repo *git.Repo, remote, branch, expectBranch, expectHead string, rebase, stash bool) (string, error) {
	if remote == "" || branch == "" || expectBranch == "" || strings.HasPrefix(remote, "-") || strings.ContainsAny(remote, " \t\r\n\x00") || strings.HasPrefix(branch, "-") || strings.HasSuffix(branch, "/") || strings.ContainsAny(branch, " \t\r\n\x00") {
		return "", fmt.Errorf("cannot pull: invalid remote branch")
	}
	st, err := repo.Status()
	if err != nil {
		return "", fmt.Errorf("cannot pull %s/%s: reading the repository state failed: %w", remote, branch, err)
	}
	if st.State != "" {
		return "", fmt.Errorf("cannot pull %s/%s: a %s is in progress; finish or abort it first", remote, branch, st.State)
	}
	if st.Branch != expectBranch || st.Head != expectHead {
		return "", fmt.Errorf("cannot pull %s/%s: HEAD or the current branch changed after the dialog opened; review the repository and try again", remote, branch)
	}
	refs, err := repo.Refs()
	if err != nil {
		return "", fmt.Errorf("cannot pull %s/%s: reading repository references failed: %w", remote, branch, err)
	}
	if !slices.Contains(refs.Remotes, remote) {
		return "", fmt.Errorf("cannot pull %s/%s: remote %q no longer exists", remote, branch, remote)
	}
	note, err := repo.PullNote(git.PullOptions{Remote: remote, Branch: branch, Rebase: rebase, Stash: stash})
	if err != nil {
		return "", errors.New(git.RedactText(err.Error()))
	}
	return note, nil
}

// CheckoutTagWithGuard re-validates the repository against what the Checkout
// Commit confirmation captured before it detaches HEAD:
//
//   - the tag must still verify, still exist, and still name the exact commit
//     the user confirmed — a tag deleted or retargeted since the dialog
//     opened is a different target and never checked out;
//   - the status must still be readable, no merge, rebase, cherry-pick or
//     revert may be in progress, and HEAD and the branch must still be
//     exactly where the confirmation saw them.
//
// Only then does the checkout run — plain, so Git itself refuses when local
// changes would be overwritten, without touching the working tree, the index
// or HEAD. The checks run on every attempt, including the retry a blocked
// checkout offers: force is the retry's choice alone and decides whether git
// may discard what is in the way.
func CheckoutTagWithGuard(repo *git.Repo, tagName, expectedCommitOID, expectedHead, expectedBranch string, force bool) error {
	info, err := repo.TagRefInfo(tagName)
	if err != nil {
		return fmt.Errorf("cannot check out: verifying tag %s failed: %w", tagName, err)
	}
	if info.CommitOID != expectedCommitOID {
		return fmt.Errorf("cannot check out: tag %s moved to another commit after the dialog opened; review the repository and try again", tagName)
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot check out: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot check out: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot check out: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	if force {
		return repo.CheckoutForce(info.CommitOID)
	}
	return repo.Checkout(info.CommitOID)
}
