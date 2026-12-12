package ops

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/hosted"
)

// PushDialogRequest is the immutable description of one push the dialog
// confirmed: the fields as the user set them and the repository state the
// push was agreed against. The worker receives it by value and never reads
// the dialog draft, the app, or the store.
type PushDialogRequest struct {
	Branch             string
	Dest               string
	Remote             string
	SetUpstream        bool
	Force              bool
	Tags               bool
	ExpectedBranchHash string
	ExpectedPushTarget [32]byte
	ExpectedHeadBranch string
	ExpectedHead       string
}

// PushDialogWithGuard re-validates the repository against what the Push
// dialog captured before it pushes anything: the arguments themselves must
// be safe names, status and refs must both be readable, HEAD and the
// checked-out branch must still be exactly where the dialog saw them, the
// target remote must still exist, and the pushed branch must still point at
// the commit the dialog captured. The captured HEAD state is compared as it
// is: a sidebar dialog opened with HEAD detached at a commit or unborn on an
// orphan branch pushes exactly while the repository still sits in that same
// state. Any check failing returns the error without running git push, so a
// repository that moved behind the dialog's back is never written. Only then
// does the push run — forced exclusively through --force-with-lease. Every
// error is redacted before returning so credentials embedded in a remote URL
// never reach any error display.
func PushDialogWithGuard(repo *git.Repo, req PushDialogRequest) (note string, err error) {
	defer func() {
		if err != nil {
			err = errors.New(git.RedactText(err.Error()))
		}
	}()
	// The captured HEAD state is a branch name, a hash, or both — a born
	// branch carries both, a detached HEAD only the hash, an unborn branch
	// only the name. Both empty captures nothing at all: no readable HEAD
	// state ever looks like that, so the request itself is incomplete.
	if req.Branch == "" || req.Dest == "" || req.Remote == "" || req.ExpectedBranchHash == "" || (req.ExpectedHeadBranch == "" && req.ExpectedHead == "") {
		return "", fmt.Errorf("cannot push: the push request is incomplete")
	}
	if strings.HasPrefix(req.Remote, "-") || strings.ContainsAny(req.Remote, " \t\r\n\x00") {
		return "", fmt.Errorf("cannot push: invalid remote")
	}
	if problem := ValidateBranchName(req.Branch); problem != "" {
		return "", fmt.Errorf("cannot push %s: %s", req.Branch, problem)
	}
	if problem := ValidateBranchName(req.Dest); problem != "" {
		return "", fmt.Errorf("cannot push to %s: %s", req.Dest, problem)
	}
	status, err2 := repo.Status()
	if err2 != nil {
		return "", fmt.Errorf("cannot push %s: reading the repository state failed: %w", req.Branch, err2)
	}
	if status.Head != req.ExpectedHead || status.Branch != req.ExpectedHeadBranch {
		return "", fmt.Errorf("cannot push %s: HEAD or the current branch changed after the dialog opened; review the repository and try again", req.Branch)
	}
	refs, err2 := repo.Refs()
	if err2 != nil {
		return "", fmt.Errorf("cannot push %s: reading repository references failed: %w", req.Branch, err2)
	}
	if !slices.Contains(refs.Remotes, req.Remote) {
		return "", fmt.Errorf("cannot push %s: remote %q no longer exists", req.Branch, req.Remote)
	}
	local := FindLocalBranch(refs, req.Branch)
	if local == nil {
		return "", fmt.Errorf("cannot push %s: the branch no longer exists", req.Branch)
	}
	if local.Hash != req.ExpectedBranchHash {
		return "", fmt.Errorf("cannot push %s: the branch moved after the dialog opened; review the repository and try again", req.Branch)
	}
	// The refs half of the HEAD check shares the torn-read refusal the status
	// half already enforces: a born branch must still be the current one at
	// the captured commit, while a detached or unborn HEAD must still find
	// no current branch at all — one checked out now, at any commit, means
	// the repository left the state the push was confirmed against.
	cur := CurrentBranchOf(refs)
	if req.ExpectedHeadBranch != "" && req.ExpectedHead != "" {
		if cur == nil || cur.Name != req.ExpectedHeadBranch || cur.Hash != req.ExpectedHead {
			return "", fmt.Errorf("cannot push %s: HEAD or the current branch changed after the dialog opened; review the repository and try again", req.Branch)
		}
	} else if cur != nil {
		return "", fmt.Errorf("cannot push %s: HEAD or the current branch changed after the dialog opened; review the repository and try again", req.Branch)
	}
	if err := checkPushDestination(repo, req.Remote, req.ExpectedPushTarget); err != nil {
		return "", err
	}
	note, err2 = repo.PushNote(req.Remote, req.Branch, req.Dest, req.SetUpstream, req.Force, req.Tags)
	if err2 != nil {
		return "", FormatPushError(err2, req.Force)
	}
	return note, nil
}

// pushRejection is one reference a git push --porcelain run refused: the
// source and destination of the update and git's one-line reason.
type pushRejection struct {
	src     string
	dst     string
	summary string
}

// pushRejections reads the rejected lines of a push --porcelain output: the
// ones led by "!". Git writes them to standard output while standard error
// carries only the generic failure, so lease rejections would otherwise lose
// their reason on the way to the toolbar.
func pushRejections(stdout []byte) []pushRejection {
	var out []pushRejection
	for line := range strings.Lines(string(stdout)) {
		line = strings.TrimRight(line, "\r\n")
		if !strings.HasPrefix(line, "!\t") {
			continue
		}
		rest := strings.TrimPrefix(line, "!\t")
		spec, summary, _ := strings.Cut(rest, "\t")
		src, dst, _ := strings.Cut(spec, ":")
		out = append(out, pushRejection{src: src, dst: dst, summary: strings.TrimSpace(summary)})
	}
	return out
}

// FormatPushError turns a failed push into the error the user reads. A lease
// rejection — the remote moved since the last fetch, so --force-with-lease
// refused — answers with the reason first, because both the session error
// and the 240-pixel toolbar strip cut off anything trailing. Other rejected
// references merge their porcelain reason into the error when the error does
// not already carry it: git prints those to standard output only.
func FormatPushError(err error, force bool) error {
	if err == nil {
		return nil
	}
	text := err.Error()
	var rejects []pushRejection
	var ge *git.Error
	if errors.As(err, &ge) {
		rejects = pushRejections(ge.Stdout)
	}
	stale := strings.Contains(strings.ToLower(text), "stale info")
	if !stale {
		for _, r := range rejects {
			if strings.Contains(strings.ToLower(r.summary), "stale info") {
				stale = true
				break
			}
		}
	}
	if stale {
		prefix := "Push rejected (stale info)"
		if force {
			prefix = "Force push rejected (stale info)"
		}
		msg := prefix + ": remote was updated since your last fetch; fetch and review before retrying."
		var refs []string
		for _, r := range rejects {
			if strings.Contains(strings.ToLower(r.summary), "stale info") && r.src != "" {
				refs = append(refs, r.src+":"+r.dst)
			}
		}
		if len(refs) > 0 {
			msg += " Rejected: " + strings.Join(refs, ", ") + "."
		}
		return errors.New(msg)
	}
	var extra []string
	for _, r := range rejects {
		if r.summary != "" && !strings.Contains(text, r.summary) {
			extra = append(extra, r.summary)
		}
	}
	if len(extra) > 0 {
		return errors.New(text + "; " + strings.Join(extra, "; "))
	}
	return err
}

// PushPRWithGuard is the worker-side verification of Push and Create Pull
// Request: the branch must still exist at the hash the dialog captured, and
// the remote must still exist with exactly the verified URL the dialog
// captured, a URL that still resolves to a pull request page. Any refusal
// returns before the push runs, so nothing is written and no page opens;
// the pull request URL is handed back only with a successful push.
func PushPRWithGuard(repo *git.Repo, branch, expectHash, remote, expectURL string, destination [32]byte) (string, error) {
	refs, err := repo.Refs()
	if err != nil {
		return "", fmt.Errorf("cannot push and create a pull request: reading the references failed: %w", err)
	}
	var found *git.Branch
	for i := range refs.Branches {
		if refs.Branches[i].Name == branch {
			found = &refs.Branches[i]
			break
		}
	}
	if found == nil {
		return "", fmt.Errorf("cannot push and create a pull request: the branch %s no longer exists; review the repository and try again", branch)
	}
	if found.Hash != expectHash {
		return "", fmt.Errorf("cannot push and create a pull request: the branch %s moved after the dialog opened; review the repository and try again", branch)
	}
	rawurl, err := repo.RemoteURL(remote)
	if err != nil {
		return "", fmt.Errorf("cannot push and create a pull request: the remote %s was removed or its URL cannot be read; review the repository and try again", remote)
	}
	if rawurl != expectURL {
		return "", fmt.Errorf("cannot push and create a pull request: the URL of remote %s changed after the dialog opened (was %s); review the repository and try again", remote, git.RedactText(expectURL))
	}
	web, ok := hosted.Parse(rawurl)
	if !ok {
		return "", fmt.Errorf("cannot push and create a pull request: the URL of remote %s no longer names a hosted repository; review the repository and try again", remote)
	}
	if err := checkPushDestination(repo, remote, destination); err != nil {
		return "", err
	}
	if err := repo.Push(remote, branch, true, false, false); err != nil {
		return "", errors.New(git.RedactText(err.Error()))
	}
	return web.PullRequestPage(branch), nil
}

// CurrentBranchOf returns the checked-out branch of refs, nil when detached.
func CurrentBranchOf(refs git.Refs) *git.Branch {
	for i := range refs.Branches {
		if refs.Branches[i].Current {
			return &refs.Branches[i]
		}
	}
	return nil
}

// SplitBranchUpstream splits a short upstream name such as "origin/feature/x"
// into its remote and remote branch name against the repository's configured
// remotes, preferring the longest matching remote prefix so names containing
// slashes resolve unambiguously. The split itself is git.SplitRemoteName, the
// same attribution the reference scan gives every remote-tracking branch.
func SplitBranchUpstream(upstream string, remotes []string) (remote, remoteBranch string, ok bool) {
	return git.SplitRemoteName(upstream, remotes)
}

// LiveUpstreamOf splits the branch's upstream into its remote and the branch
// name there when the upstream exists, is not gone, and its remote is still
// configured; the third value is false in every other case, including an
// upstream whose remote was deleted since the tracking was set up.
func LiveUpstreamOf(b git.Branch, remotes []string) (remote, remoteBranch string, ok bool) {
	if b.Upstream == "" || b.Gone {
		return "", "", false
	}
	return SplitBranchUpstream(b.Upstream, remotes)
}

// PushDialogDefaults derives the dialog's initial fields for one local
// branch: the remote and remote branch name of a live upstream, or the
// repository's default remote and the branch's own name when there is none.
// Upstream tracking is offered exactly when the branch has no live upstream
// yet; force and tags are never offered by default.
func PushDialogDefaults(b git.Branch, remotes []string) (remote, dest string, setUpstream bool) {
	if upRemote, upBranch, ok := LiveUpstreamOf(b, remotes); ok {
		return upRemote, upBranch, false
	}
	return DefaultRemoteOf(git.Refs{Remotes: remotes}), b.Name, true
}

// NormalizePushDest reduces a typed remote branch name to the branch it
// means: surrounding whitespace is never part of it, and the refs/heads/
// prefix of a full ref is the spelling, not the name.
func NormalizePushDest(raw string) string {
	return strings.TrimPrefix(strings.TrimSpace(raw), "refs/heads/")
}

// PushDestProblem says why the normalized remote branch name cannot be
// pushed to, empty when it can. It shares the character rules of the branch
// dialogs.
func PushDestProblem(raw string) string {
	if NormalizePushDest(raw) == "" {
		return "Enter a remote branch name"
	}
	return ValidateBranchName(NormalizePushDest(raw))
}

func checkPushDestination(repo *git.Repo, remote string, expected [32]byte) error {
	target, err := repo.PushTargetID(remote)
	if err != nil {
		return err
	}
	if target != expected {
		return fmt.Errorf("cannot push: the destination of %s changed or could not be verified. Refresh and review the remote before pushing again", remote)
	}
	return nil
}

// QuickPushWithGuard uses live refs, but a remote seen in a loaded snapshot
// must still point to the same destinations. Only a failed load has no snapshot.
func QuickPushWithGuard(repo *git.Repo, destinations map[string][32]byte) (string, error) {
	refs, err := repo.Refs()
	if err != nil {
		return "", err
	}
	// A born branch never pays for the probe: only when no current branch
	// is among the refs does the worker classify HEAD live, so the hot
	// path adds no process or SSH round-trip. The probe preserves the
	// error of a corrupt repository or a dropped connection instead of
	// misreading it as unborn or detached.
	headKind := git.HEADBranch
	if CurrentBranchOf(refs) == nil {
		headKind, _, err = repo.HeadState()
		if err != nil {
			return "", err
		}
		if headKind == git.HEADBranch {
			// HEAD moved onto a born branch between Refs and HeadState:
			// re-read once so the target names that branch rather than a
			// stale or empty one.
			refs, err = repo.Refs()
			if err != nil {
				return "", err
			}
		}
	}
	target, err := ResolvePushTarget(refs, headKind)
	if err != nil {
		return "", err
	}
	if destinations != nil {
		if err := checkPushDestination(repo, target.Remote, destinations[target.Remote]); err != nil {
			return "", err
		}
	}
	return repo.PushNote(target.Remote, target.Branch, target.Dest, target.SetUpstream, false, false)
}

// PushTarget is the branch and remote a Push click sends. The worker resolves
// it from live refs so the decision never depends on a stale snapshot. Every
// target names its remote, its local branch and the branch it lands on, so
// the push the user configured through push.default, remote.pushDefault or
// branch.<name>.pushRemote can never redirect it.
type PushTarget struct {
	Branch      string
	Remote      string
	Dest        string
	SetUpstream bool
}

// DefaultRemoteOf is the repository's primary remote: origin when there is
// one, otherwise the first remote.
func DefaultRemoteOf(refs git.Refs) string {
	for _, r := range refs.Remotes {
		if r == "origin" {
			return r
		}
	}
	if len(refs.Remotes) > 0 {
		return refs.Remotes[0]
	}
	return ""
}

// Push pre-flight validation messages. The unborn-branch text is checked
// first, so an empty repository or a not yet committed --orphan branch is
// never misread as a detached HEAD.
const (
	ErrMsgPushDetached = "HEAD is detached: check out a branch to push it."
	ErrMsgPushUnborn   = "Current branch has no commits yet: make a commit before pushing."
	ErrMsgPushNoRemote = "The repository has no remote to push to."
	ErrMsgPushNoBranch = "HEAD does not point to a local branch."
)

// SnapshotHeadKind classifies the HEAD state from a loaded snapshot without
// running git: the refs half decides a born branch, and the status half — read
// in the same snapshot — separates an unborn branch (no head yet, but a branch
// name) from a detached HEAD (a head but no branch). The second return value
// is false for every inconsistent combination, so the caller falls through to
// the worker's live probe instead of trusting a snapshot torn by a concurrent
// checkout between its two reads.
func SnapshotHeadKind(refs git.Refs, status git.Status) (git.HEADKind, bool) {
	if CurrentBranchOf(refs) != nil {
		return git.HEADBranch, true
	}
	if status.Head == "" {
		if status.Branch != "" && status.Branch != "(unknown)" {
			return git.HEADUnborn, true
		}
		return 0, false
	}
	if status.Branch == "" {
		return git.HEADDetached, true
	}
	return 0, false
}

// ResolvePushTarget applies the push decision to refs and the HEAD state,
// sharing the Push dialog's defaults: the source side is validated before the
// destination side, so an unborn branch reports before a missing remote
// exactly like a detached HEAD does. A branch with a live upstream pushes to
// the upstream's remote and the branch it tracks there; a branch without one
// publishes to the default remote under its own name with upstream tracking —
// the upstream that cannot be split against the configured remotes, because
// its remote was deleted since the tracking was set up, counts as none. An
// unborn branch, a detached HEAD, or a remoteless repository is a pre-flight
// validation error. The resolved target always names its remote and branches
// explicitly: the push never falls back to a bare git push, so neither
// push.default nor the pushRemote configuration can redirect or widen it.
func ResolvePushTarget(refs git.Refs, headKind git.HEADKind) (PushTarget, error) {
	switch headKind {
	case git.HEADUnborn:
		return PushTarget{}, errors.New(ErrMsgPushUnborn)
	case git.HEADDetached:
		return PushTarget{}, errors.New(ErrMsgPushDetached)
	}
	b := CurrentBranchOf(refs)
	if b == nil {
		return PushTarget{}, errors.New(ErrMsgPushNoBranch)
	}
	if upRemote, upBranch, ok := LiveUpstreamOf(*b, refs.Remotes); ok {
		return PushTarget{Branch: b.Name, Remote: upRemote, Dest: upBranch}, nil
	}
	remote := DefaultRemoteOf(refs)
	if remote == "" {
		return PushTarget{}, errors.New(ErrMsgPushNoRemote)
	}
	return PushTarget{Branch: b.Name, Remote: remote, Dest: b.Name, SetUpstream: true}, nil
}
