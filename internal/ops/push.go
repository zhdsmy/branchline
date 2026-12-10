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
func PushPRWithGuard(repo *git.Repo, branch, expectHash, remote, expectURL string) (string, error) {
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
