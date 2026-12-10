package ops

import "github.com/zhdsmy/branchline/internal/git"

// RepoWithAskPass returns a shallow copy of r whose executor asks through ask,
// like (*git.Repo).WithoutPrompts but in reverse. Snapshot reads keep using the
// original promptless repository; only sync operations use the copy.
//
// creds are the hosting-account credentials bound for the operation — the
// GitHub token of this Mac. Only a local executor receives them: on a server
// they would travel over ssh to a third party the token is not for, so an
// SSH executor keeps asking the user as it always did.
func RepoWithAskPass(r *git.Repo, ask *git.AskPass, creds []git.Credential) *git.Repo {
	if r == nil || ask == nil {
		return r
	}
	switch ex := r.Exec.(type) {
	case *git.SSHExecutor:
		cp := *ex
		cp.AskPass = ask
		return r.WithExecutor(&cp)
	case *git.LocalExecutor:
		cp := *ex
		cp.AskPass = ask
		cp.Credentials = creds
		return r.WithExecutor(&cp)
	default:
		return r
	}
}
