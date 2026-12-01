package git

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// SplitRemoteName splits a remote-tracking branch name such as
// "team/x/alpha" into its remote and branch against the repository's
// configured remotes, preferring the longest matching remote name so a
// remote whose own name holds a slash resolves unambiguously: with team
// and team/x both configured, team/x/alpha is alpha of team/x. ok is false
// when no configured remote prefixes the name; a tracking reference whose
// remote is no longer configured never resolves here, and its callers fall
// back to the name's first segment.
func SplitRemoteName(name string, remotes []string) (remote, branch string, ok bool) {
	if name == "" {
		return "", "", false
	}
	best := ""
	for _, r := range remotes {
		if r == "" || len(r) <= len(best) {
			continue
		}
		if strings.HasPrefix(name, r+"/") && len(name) > len(r)+1 {
			best = r
		}
	}
	if best == "" {
		return "", "", false
	}
	return best, name[len(best)+1:], true
}

// Refs returns the branches, remote branches and tags. References are
// scanned in two passes: branches and remote branches without peeling, then
// tags peeling each annotated tag to the commit it names. for-each-ref
// prints references ordered by full name, so heads, remotes and tags read
// in the same order one scan would print them. Every remote-tracking branch
// is then attributed to its configured remote by the longest remote name
// that prefixes it, so a remote whose own name holds a slash keeps its
// branches whole; a reference whose remote is no longer configured keeps
// the first-segment attribution the scan gave it. The remotes list is the
// real remotes only: first in the order their tracking references appear,
// then the configured remotes no reference names yet — never a truncated
// segment of a longer remote name.
func (r *Repo) Refs() (Refs, error) {
	out, err := r.run(quick, "for-each-ref", "--format="+refFormatBranches, "refs/heads", "refs/remotes")
	if err != nil {
		return Refs{}, err
	}
	tags, err := r.run(quick, "for-each-ref", "--format="+refFormatTags, "refs/tags")
	if err != nil {
		return Refs{}, err
	}
	if len(out) > 0 && len(tags) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	refs := ParseRefs(append(out, tags...))
	var configured []string
	if out, err := r.run(quick, "remote"); err == nil {
		configured = strings.Fields(string(out))
	}
	for i := range refs.Remote {
		if remote, _, ok := SplitRemoteName(refs.Remote[i].Name, configured); ok {
			refs.Remote[i].Remote = remote
		}
	}
	// The scan's remotes list keyed on the first segment: rebuild it on the
	// attributed remotes, in the order their references appear, and append
	// the configured remotes no branch was fetched from yet.
	var remotes []string
	have := map[string]bool{}
	for _, b := range refs.Remote {
		if !have[b.Remote] {
			have[b.Remote] = true
			remotes = append(remotes, b.Remote)
		}
	}
	for _, n := range configured {
		if !have[n] {
			have[n] = true
			remotes = append(remotes, n)
		}
	}
	refs.Remotes = remotes
	if name := r.originDefault(); name != "" {
		refs.Default = name
	}
	return refs, nil
}

// originDefault reads the branch refs/remotes/origin/HEAD points at.
func (r *Repo) originDefault() string {
	out, err := r.run(quick, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return ""
	}
	name := strings.TrimSpace(string(out))
	name = strings.TrimPrefix(name, "origin/")
	if name == "" || name == "HEAD" {
		return ""
	}
	return name
}

// Checkout switches to a branch or, detached, to a commit.
// Local changes that would be overwritten stop it.
func (r *Repo) Checkout(rev string) error {
	return r.checkout(rev, false)
}

// CheckoutForce switches to rev and discards local changes that would
// be overwritten. It is git checkout -f.
func (r *Repo) CheckoutForce(rev string) error {
	return r.checkout(rev, true)
}

func (r *Repo) checkout(rev string, force bool) error {
	rev = strings.TrimSpace(rev)
	if rev == "" {
		return fmt.Errorf("checkout needs a revision")
	}
	args := []string{"checkout"}
	if force {
		args = append(args, "-f")
	}
	args = withEndOfOptions(args, rev)
	args = append(args, "--")
	_, err := r.run(quick, args...)
	return err
}

// CheckoutRemote makes a local branch tracking a remote branch, such as
// origin/feature, and switches to it; it switches to the local branch
// when it exists.
func (r *Repo) CheckoutRemote(remoteBranch string) error {
	_, local, ok := strings.Cut(remoteBranch, "/")
	if !ok {
		return fmt.Errorf("%s is not a remote branch", remoteBranch)
	}
	if _, err := r.run(quick, "rev-parse", "--verify", "--quiet", "refs/heads/"+local); err == nil {
		return r.Checkout(local)
	}
	args := withEndOfOptions([]string{"checkout", "-b", local, "--track"}, remoteBranch)
	_, err := r.run(quick, append(args, "--")...)
	return err
}

// CreateBranch makes a branch at rev, HEAD when empty, and switches to it
// when checkout is set.
func (r *Repo) CreateBranch(name, rev string, checkout bool) error {
	return r.CreateBranchForce(name, rev, checkout, false)
}

// CreateBranchForce makes a branch at rev. When checkout and force are
// both set, switching to it discards local changes that would be overwritten.
func (r *Repo) CreateBranchForce(name, rev string, checkout, force bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("a branch needs a name")
	}
	if rev == "" {
		rev = "HEAD"
	}
	if checkout {
		args := []string{"checkout"}
		if force {
			args = append(args, "-f")
		}
		args = append(args, "-b", name)
		args = withEndOfOptions(args, rev)
		args = append(args, "--")
		_, err := r.run(quick, args...)
		return err
	}
	_, err := r.run(quick, withDashdash([]string{"branch"}, name, rev)...)
	return err
}

// DeleteBranch deletes a local branch, forcing when force is set.
func (r *Repo) DeleteBranch(name string, force bool) error {
	flag := "-d"
	if force {
		flag = "-D"
	}
	_, err := r.run(quick, withDashdash([]string{"branch", flag}, name)...)
	return err
}

// RenameBranch renames a local branch.
func (r *Repo) RenameBranch(old, name string) error {
	_, err := r.run(quick, withDashdash([]string{"branch", "-m"}, old, name)...)
	return err
}

// TrackBranch makes local track remoteBranch, such as origin/feature.
// It does not switch branches or change commits.
func (r *Repo) TrackBranch(local, remoteBranch string) error {
	local, remoteBranch = strings.TrimSpace(local), strings.TrimSpace(remoteBranch)
	if local == "" || !strings.Contains(remoteBranch, "/") {
		return fmt.Errorf("tracking needs a local branch and a remote branch")
	}
	_, err := r.run(quick, withDashdash([]string{"branch", "--set-upstream-to", remoteBranch}, local)...)
	return err
}

// Reset moves the current branch to rev: mode is soft, mixed, hard or
// keep. Keep stops instead of losing local changes to files that differ.
// The revision is resolved to its commit first: handing it to git reset
// directly lets a revision that resolves to nothing — HEAD of a repository
// without commits above all — pass for the empty tree, so a hard reset
// would silently delete every tracked file instead of failing.
func (r *Repo) Reset(rev, mode string) error {
	switch mode {
	case "soft", "mixed", "hard", "keep":
	default:
		return fmt.Errorf("unknown reset mode %q", mode)
	}
	// rev-parse --verify prints exactly the resolved commit id on standard
	// output or fails: the plain form echoes arguments it cannot read —
	// including --end-of-options itself — on standard output, which a
	// successful resolution could never be told apart from. --end-of-options
	// keeps a revision that starts with "-" from being read as rev-parse's
	// own options.
	out, err := r.run(quick, withEndOfOptions([]string{"rev-parse", "--verify"}, rev+"^{commit}")...)
	if err != nil {
		return fmt.Errorf("cannot reset to %q: %w", rev, err)
	}
	target := strings.TrimSpace(string(out))
	if !isHex(target) {
		return fmt.Errorf("cannot reset: %q does not resolve to a commit", rev)
	}
	_, err = r.run(quick, append([]string{"reset", "--" + mode, target}, "--")...)
	return err
}

// CreateTag tags rev, annotated when message is not empty.
func (r *Repo) CreateTag(name, rev, message string) error {
	if message == "" {
		_, err := r.run(quick, withDashdash([]string{"tag"}, name, rev)...)
		return err
	}
	_, err := r.runInput(quick, []byte(message), withDashdash([]string{"tag", "-a", "-F", "-"}, name, rev)...)
	return err
}

// DeleteTag deletes a local tag.
func (r *Repo) DeleteTag(name string) error {
	_, err := r.run(quick, withDashdash([]string{"tag", "-d"}, name)...)
	return err
}

// Branches returns local branch names.
func (r *Repo) CheckoutBranch(name string) error {
	return r.Checkout(name)
}

// CurrentBranch returns the branch checked out, or "" when detached.
func (r *Repo) CurrentBranch() (string, error) {
	out, err := r.run(quick, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(string(out))
	if name == "HEAD" {
		return "", nil
	}
	return name, nil
}

// DefaultBranch returns the branch HEAD starts from: the remote named
// by origin/HEAD when it exists, otherwise the local init.defaultBranch.
func (r *Repo) DefaultBranch() (string, error) {
	if name := r.originDefault(); name != "" {
		return name, nil
	}
	out, err := r.run(quick, "config", "--get", "init.defaultBranch")
	if err != nil {
		return "", nil
	}
	return strings.TrimSpace(string(out)), nil
}

// CheckoutRemoteAs makes local, a new branch tracking remoteBranch such
// as origin/feature, and switches to it. force discards local changes
// that would be overwritten.
func (r *Repo) CheckoutRemoteAs(remoteBranch, local string, force bool) error {
	remoteBranch, local = strings.TrimSpace(remoteBranch), strings.TrimSpace(local)
	if !strings.Contains(remoteBranch, "/") || local == "" {
		return fmt.Errorf("tracking needs a remote branch and a local name")
	}
	args := []string{"checkout"}
	if force {
		args = append(args, "-f")
	}
	args = append(args, "-b", local, "--track")
	args = withEndOfOptions(args, remoteBranch)
	_, err := r.run(quick, append(args, "--")...)
	return err
}

// RemoveBranchOptions are the choices of the Delete Branch dialog.
type RemoveBranchOptions struct {
	Name string
	// Force deletes the branch even when it is not merged.
	Force bool
	// Worktree is a linked checkout of the branch, removed first.
	Worktree string
}

// TagDetail is what Show Tag Details shows.
type TagDetail struct {
	Name string
	// Annotated is false for a lightweight tag, which has no tagger or message.
	Annotated   bool
	Target      string // the commit the tag names
	Tagger      string
	TaggerEmail string
	Date        time.Time
	Message     string
}

// TagInfo reads the tagger, date and message of a tag.
func (r *Repo) TagInfo(name string) (TagDetail, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return TagDetail{}, fmt.Errorf("a tag name is required")
	}
	const format = "%(objecttype)%00%(objectname)%00%(*objectname)%00%(taggername)%00%(taggeremail)%00%(taggerdate:unix)%00%(contents)"
	out, err := r.run(quick, "for-each-ref", "--format="+format, "refs/tags/"+name)
	if err != nil {
		return TagDetail{}, err
	}
	if len(out) == 0 {
		return TagDetail{}, fmt.Errorf("there is no tag %s", name)
	}
	f := strings.SplitN(strings.TrimSuffix(string(out), "\n"), "\x00", 7)
	for len(f) < 7 {
		f = append(f, "")
	}
	d := TagDetail{Name: name, Annotated: f[0] == "tag", Target: f[1]}
	if !d.Annotated {
		return d, nil
	}
	d.Target = f[2]
	d.Tagger = f[3]
	d.TaggerEmail = strings.Trim(f[4], "<>")
	if sec, err := strconv.ParseInt(strings.TrimSpace(f[5]), 10, 64); err == nil {
		d.Date = time.Unix(sec, 0)
	}
	d.Message = strings.TrimRight(f[6], "\n")
	return d, nil
}

// StartBranch is Lean Branching's Start Branch: it fetches fetchRemote
// when set, then creates name at at, such as origin/main, without
// tracking it, and switches to it. force discards local changes that
// would be overwritten.
func (r *Repo) StartBranch(name, at, fetchRemote string, force bool) error {
	name, at = strings.TrimSpace(name), strings.TrimSpace(at)
	if name == "" || at == "" {
		return fmt.Errorf("a branch needs a name and a start")
	}
	if fetchRemote = strings.TrimSpace(fetchRemote); fetchRemote != "" {
		if err := r.FetchOpts(FetchOptions{Remote: fetchRemote}); err != nil {
			return err
		}
	}
	args := []string{"checkout"}
	if force {
		args = append(args, "-f")
	}
	args = append(args, "--no-track", "-b", name)
	args = withEndOfOptions(args, at)
	_, err := r.run(quick, append(args, "--")...)
	return err
}
