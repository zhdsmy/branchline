package ops

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// PullRequestCheckout is what Check Out Pull Request captured on the UI
// thread: the remote the list was read for and the URL it had, the pull
// request's number and — for one whose branch lives in this very
// repository — that branch, the local name typed, and the HEAD and branch
// the checkout must still find.
type PullRequestCheckout struct {
	Remote    string
	RemoteURL string
	Number    int
	// SameRepo marks a pull request whose head branch Head is a branch of
	// the remote itself; a pull request from a fork — or from a deleted
	// one — is fetched through refs/pull/<n>/head instead.
	SameRepo     bool
	Head         string
	Local        string
	ExpectHead   string
	ExpectBranch string
}

// CheckoutPullRequestWithGuard checks the pull request out as the local
// branch pr.Local after re-reading everything the dialog assumed: no
// operation in progress, HEAD and the current branch unmoved, the remote's
// URL unchanged and the local name still free. A same-repository pull
// request fetches its branch into the remote-tracking reference and checks
// it out as a tracking branch, switching instead to an existing local
// branch that already tracks it; a fork's pull request fetches
// refs/pull/<n>/head and starts a branch without upstream at it. force
// discards local changes that would be overwritten. Errors are redacted:
// the remote URL can hold credentials.
func CheckoutPullRequestWithGuard(repo *git.Repo, pr PullRequestCheckout, force bool) error {
	what := "cannot check out pull request #" + strconv.Itoa(pr.Number)
	if pr.Number <= 0 {
		return fmt.Errorf("cannot check out the pull request: invalid number")
	}
	if pr.Remote == "" || strings.HasPrefix(pr.Remote, "-") || strings.ContainsAny(pr.Remote, " \t\r\n\x00") {
		return fmt.Errorf("%s: invalid remote", what)
	}
	if pr.SameRepo && (pr.Head == "" || strings.HasPrefix(pr.Head, "-") || git.RefNameProblem(pr.Head) != "") {
		return fmt.Errorf("%s: its branch name cannot be fetched", what)
	}
	local := pr.Local
	if local == "" || strings.HasPrefix(local, "-") || strings.HasSuffix(local, "/") || strings.ContainsAny(local, " \t\r\n\x00") || git.RefNameProblem(local) != "" {
		return fmt.Errorf("%s: invalid local branch name", what)
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("%s: reading the repository state failed: %w", what, err)
	}
	if st.State != "" {
		return fmt.Errorf("%s: a %s is in progress; finish or abort it first", what, st.State)
	}
	if st.Head != pr.ExpectHead || st.Branch != pr.ExpectBranch {
		return fmt.Errorf("%s: HEAD or the current branch changed after the dialog opened; review the repository and try again", what)
	}
	rawurl, err := repo.RemoteURL(pr.Remote)
	if err != nil {
		return fmt.Errorf("%s: the remote %s was removed or its URL cannot be read; review the repository and try again", what, pr.Remote)
	}
	if rawurl != pr.RemoteURL {
		return fmt.Errorf("%s: the URL of remote %s changed after the dialog opened (was %s); review the repository and try again", what, pr.Remote, git.RedactText(pr.RemoteURL))
	}
	refs, err := repo.Refs()
	if err != nil {
		return fmt.Errorf("%s: reading the branches failed: %w", what, err)
	}
	tracking := pr.Remote + "/" + pr.Head
	switchTo := false
	for _, br := range refs.Branches {
		if br.Name != local {
			continue
		}
		if !pr.SameRepo || br.Upstream != tracking {
			return fmt.Errorf("%s: a branch named %s already exists", what, local)
		}
		switchTo = true
	}
	if pr.SameRepo {
		if err := repo.FetchRefspec(pr.Remote, "+refs/heads/"+pr.Head+":refs/remotes/"+tracking); err != nil {
			return fmt.Errorf("%s: fetching its branch failed: %s", what, git.RedactText(err.Error()))
		}
		switch {
		case switchTo && force:
			return repo.CheckoutForce(local)
		case switchTo:
			return repo.Checkout(local)
		}
		return repo.CheckoutRemoteAs(tracking, local, force)
	}
	if err := repo.FetchRefspec(pr.Remote, "refs/pull/"+strconv.Itoa(pr.Number)+"/head"); err != nil {
		return fmt.Errorf("%s: fetching it failed: %s", what, git.RedactText(err.Error()))
	}
	oid, err := repo.PathHash("FETCH_HEAD^{commit}")
	if err != nil {
		return fmt.Errorf("%s: the fetched pull request does not resolve to a commit: %w", what, err)
	}
	return repo.CreateBranchForce(local, oid, true, force)
}
