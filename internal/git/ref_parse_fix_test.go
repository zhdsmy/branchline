package git

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// refParseFixRepo makes a repository with one commit on main and a bare
// remote wired under the given name, so tests can push any branch shape to
// it and fetch the tracking references back.
func refParseFixRepo(t *testing.T, remoteName string) (dir, bare string, r *Repo) {
	t.Helper()
	dir, _ = linearRepo(t, 1)
	bare = filepath.Join(t.TempDir(), "bare.git")
	gitRun(t, "", "init", "--bare", "-q", bare)
	gitRun(t, dir, "remote", "add", remoteName, bare)
	return dir, bare, New(&LocalExecutor{Dir: dir})
}

// remoteBranchNames returns the short names of the remote-tracking branches.
func remoteBranchNames(refs Refs) []string {
	var names []string
	for _, rb := range refs.Remote {
		names = append(names, rb.Name)
	}
	return names
}

// findRemoteBranchGit returns the remote-tracking branch of the name, or
// nil.
func findRemoteBranchGit(refs Refs, name string) *Branch {
	for i := range refs.Remote {
		if refs.Remote[i].Name == name {
			return &refs.Remote[i]
		}
	}
	return nil
}

// A branch literally named HEAD on the server survives parsing: fetching it
// stores refs/remotes/origin/HEAD as a plain reference, and only symbolic
// references may be dropped, so the scan lists it as the remote branch
// origin/HEAD of the remote origin.
func TestRefParseFixRemoteBranchNamedHeadSurvivesParsing(t *testing.T) {
	dir, bare, r := refParseFixRepo(t, "origin")
	gitRun(t, dir, "push", "-q", "origin", "main:refs/heads/HEAD", "main:refs/heads/ordinary")
	gitRun(t, dir, "fetch", "-q", "origin")
	if out := gitOut(t, dir, "branch", "-r", "--list", "origin/HEAD"); out != "origin/HEAD" {
		t.Fatalf("fixture broken: git branch -r does not list origin/HEAD: %q", out)
	}
	if gitOut(t, bare, "rev-parse", "--verify", "refs/heads/HEAD") == "" {
		t.Fatal("fixture broken: the server lost its HEAD branch")
	}

	refs, err := r.Refs()
	if err != nil {
		t.Fatalf("Refs: %v", err)
	}
	rb := findRemoteBranchGit(refs, "origin/HEAD")
	if rb == nil {
		t.Fatalf("the remote branch origin/HEAD is missing from %q", remoteBranchNames(refs))
	}
	if rb.Remote != "origin" {
		t.Fatalf("origin/HEAD belongs to remote %q, want origin", rb.Remote)
	}
	if findRemoteBranchGit(refs, "origin/ordinary") == nil {
		t.Fatalf("origin/ordinary is missing from %q", remoteBranchNames(refs))
	}
	// With no symbolic origin/HEAD there is no default branch pointer.
	if refs.Default != "" {
		t.Fatalf("default %q, want empty: refs/remotes/origin/HEAD is a plain branch here", refs.Default)
	}
}

// A symbolic refs/remotes/origin/HEAD — the default-branch pointer — is
// never listed as a remote branch, and Refs.Default still reads the branch
// it points at.
func TestRefParseFixHeadSymrefStaysUnlisted(t *testing.T) {
	dir, _, r := refParseFixRepo(t, "origin")
	gitRun(t, dir, "push", "-q", "origin", "main:refs/heads/main")
	gitRun(t, dir, "fetch", "-q", "origin")
	gitRun(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	refs, err := r.Refs()
	if err != nil {
		t.Fatalf("Refs: %v", err)
	}
	if findRemoteBranchGit(refs, "origin/HEAD") != nil {
		t.Fatalf("the symbolic origin/HEAD is listed as a branch: %q", remoteBranchNames(refs))
	}
	if refs.Default != "main" {
		t.Fatalf("default %q, want main", refs.Default)
	}
}

// With a single remote whose name holds a slash — git accepts team/x as a
// remote name — every tracking reference belongs to it whole, and the
// remotes list holds team/x without a truncated team.
func TestRefParseFixSlashNamedRemoteOwnsItsBranches(t *testing.T) {
	dir, _, r := refParseFixRepo(t, "team/x")
	gitRun(t, dir, "push", "-q", "team/x", "main:refs/heads/alpha")
	gitRun(t, dir, "fetch", "-q", "team/x")

	refs, err := r.Refs()
	if err != nil {
		t.Fatalf("Refs: %v", err)
	}
	rb := findRemoteBranchGit(refs, "team/x/alpha")
	if rb == nil {
		t.Fatalf("team/x/alpha is missing from %q", remoteBranchNames(refs))
	}
	if rb.Remote != "team/x" {
		t.Fatalf("team/x/alpha belongs to remote %q, want team/x", rb.Remote)
	}
	if !slices.Equal(refs.Remotes, []string{"team/x"}) {
		t.Fatalf("remotes %q, want exactly [team/x]", refs.Remotes)
	}
}

// When both team and team/x are configured, the longest remote name wins:
// team/x/alpha belongs to team/x while team/gamma belongs to team, and the
// remotes list holds exactly the two.
func TestRefParseFixLongestRemoteNameWins(t *testing.T) {
	dir, bare, r := refParseFixRepo(t, "team/x")
	// git remote add refuses a name nesting another remote either way, but
	// the configuration itself is legal: write it directly.
	gitRun(t, dir, "config", "remote.team.url", bare)
	gitRun(t, dir, "config", "remote.team.fetch", "+refs/heads/*:refs/remotes/team/*")
	gitRun(t, dir, "push", "-q", "team/x", "main:refs/heads/alpha")
	gitRun(t, dir, "push", "-q", "team", "main:refs/heads/gamma")
	gitRun(t, dir, "fetch", "-q", "team/x")
	gitRun(t, dir, "fetch", "-q", "team")

	refs, err := r.Refs()
	if err != nil {
		t.Fatalf("Refs: %v", err)
	}
	if rb := findRemoteBranchGit(refs, "team/x/alpha"); rb == nil || rb.Remote != "team/x" {
		t.Fatalf("team/x/alpha = %+v, want remote team/x", rb)
	}
	if rb := findRemoteBranchGit(refs, "team/gamma"); rb == nil || rb.Remote != "team" {
		t.Fatalf("team/gamma = %+v, want remote team", rb)
	}
	sorted := slices.Clone(refs.Remotes)
	slices.Sort(sorted)
	if !slices.Equal(sorted, []string{"team", "team/x"}) {
		t.Fatalf("remotes %q, want exactly team and team/x", refs.Remotes)
	}
}

// A tracking reference whose remote was removed from the configuration
// still belongs to the name before its first slash, as it always did.
func TestRefParseFixLeftoverTrackingRefKeepsFirstSegment(t *testing.T) {
	dir, _, r := refParseFixRepo(t, "origin")
	gitRun(t, dir, "push", "-q", "origin", "main:refs/heads/main")
	gitRun(t, dir, "fetch", "-q", "origin")
	hash := gitOut(t, dir, "rev-parse", "refs/remotes/origin/main")
	// The remote gone is never configured; its tracking reference is written
	// by hand, as one a removed remote leaves behind.
	gitRun(t, dir, "update-ref", "refs/remotes/gone/deep/leaf", hash)

	refs, err := r.Refs()
	if err != nil {
		t.Fatalf("Refs: %v", err)
	}
	rb := findRemoteBranchGit(refs, "gone/deep/leaf")
	if rb == nil {
		t.Fatalf("gone/deep/leaf is missing from %q", remoteBranchNames(refs))
	}
	if rb.Remote != "gone" {
		t.Fatalf("gone/deep/leaf belongs to remote %q, want the first segment gone", rb.Remote)
	}
	if !slices.Contains(refs.Remotes, "gone") {
		t.Fatalf("remotes %q, want the leftover gone listed", refs.Remotes)
	}
}

// The symbolic default-branch pointer of a slash-named remote,
// refs/remotes/team/x/HEAD, is never listed as a remote branch either.
func TestRefParseFixSlashRemoteHeadSymrefStaysUnlisted(t *testing.T) {
	dir, _, r := refParseFixRepo(t, "team/x")
	gitRun(t, dir, "push", "-q", "team/x", "main:refs/heads/alpha")
	gitRun(t, dir, "fetch", "-q", "team/x")
	gitRun(t, dir, "symbolic-ref", "refs/remotes/team/x/HEAD", "refs/remotes/team/x/alpha")

	refs, err := r.Refs()
	if err != nil {
		t.Fatalf("Refs: %v", err)
	}
	if findRemoteBranchGit(refs, "team/x/HEAD") != nil {
		t.Fatalf("the symbolic team/x/HEAD is listed as a branch: %q", remoteBranchNames(refs))
	}
	if findRemoteBranchGit(refs, "team/x/alpha") == nil {
		t.Fatalf("team/x/alpha is missing from %q", remoteBranchNames(refs))
	}
}

// Refs scans the references with the same commands as before the symref
// field was added: the symref rides along inside the two for-each-ref
// scans, so one Refs call stays at four git invocations.
func TestRefParseFixRefsCommandCountUnchanged(t *testing.T) {
	dir, _, base := refParseFixRepo(t, "origin")
	gitRun(t, dir, "push", "-q", "origin", "main:refs/heads/main")
	gitRun(t, dir, "fetch", "-q", "origin")
	log := NewCommandLog()
	r := base.WithCommandLog(log)

	if _, err := r.Refs(); err != nil {
		t.Fatalf("Refs: %v", err)
	}
	recs, dropped := log.Snapshot()
	if dropped != 0 {
		t.Fatalf("the command log dropped %d records", dropped)
	}
	if len(recs) != 4 {
		cmds := []string{}
		for _, rec := range recs {
			cmds = append(cmds, rec.Command)
		}
		t.Fatalf("Refs ran %d commands %q, want the same 4 as before the change", len(recs), cmds)
	}
	// The branch scan runs first; the other three run side by side, so
	// they are recorded in any order.
	if len(recs[0].Args) == 0 || recs[0].Args[0] != "for-each-ref" {
		t.Fatalf("command 0 is %q, want git for-each-ref", recs[0].Command)
	}
	var later []string
	for _, rec := range recs[1:] {
		if len(rec.Args) > 0 {
			later = append(later, rec.Args[0])
		}
	}
	slices.Sort(later)
	if want := []string{"for-each-ref", "remote", "symbolic-ref"}; !slices.Equal(later, want) {
		t.Fatalf("later commands %q, want git %q in any order", later, want)
	}
}

// DeleteRemoteBranchLease deletes a branch whose name starts with a dash:
// the deletion addresses it by the full reference refs/heads/-dash, which
// never reads as a command-line option. Empty names, whitespace, a trailing
// slash and a dash-leading remote name are still refused before anything is
// sent.
func TestRefParseFixDeleteDashLeadingRemoteBranch(t *testing.T) {
	dir, bare, r := refParseFixRepo(t, "origin")
	gitRun(t, dir, "push", "-q", "origin", "main:refs/heads/-dash", "main:refs/heads/keep")
	expect := gitOut(t, bare, "rev-parse", "refs/heads/-dash")

	if err := r.DeleteRemoteBranchLease("origin", "-dash", expect); err != nil {
		t.Fatalf("deleting origin/-dash failed: %v", err)
	}
	if hasRef(bare, "refs/heads/-dash") {
		t.Fatal("refs/heads/-dash survived the delete on the server")
	}
	if !hasRef(bare, "refs/heads/keep") {
		t.Fatal("refs/heads/keep is gone even though it was never deleted")
	}

	// Refused names never reach git: the command log stays empty.
	log := NewCommandLog()
	guarded := r.WithCommandLog(log)
	for _, tc := range []struct{ remote, branch string }{
		{"origin", ""},
		{"origin", "has space"},
		{"origin", "trail/"},
		{"-origin", "branch"},
		{"origin", "bad..dots"},
	} {
		if err := guarded.DeleteRemoteBranchLease(tc.remote, tc.branch, expect); err == nil {
			t.Errorf("DeleteRemoteBranchLease(%q, %q) succeeded, want a refusal", tc.remote, tc.branch)
		}
	}
	if recs, _ := log.Snapshot(); len(recs) != 0 {
		cmds := []string{}
		for _, rec := range recs {
			cmds = append(cmds, rec.Command)
		}
		t.Errorf("refused names still ran git: %q", cmds)
	}
}

// ParseRefs reads the pre-change six-field text exactly as before: a remote
// reference ending in /HEAD is dropped, because without the symref field a
// plain branch of that name cannot be told from the symbolic pointer.
func TestRefParseFixLegacySixFieldInputKeepsOldBehavior(t *testing.T) {
	const sep = "\x1f"
	hash := strings.Repeat("0", 40)
	line := func(ref string) string {
		return ref + sep + hash + sep + sep + sep + " " + sep
	}
	out := line("refs/remotes/origin/main") + "\n" + line("refs/remotes/origin/HEAD") + "\n"
	refs := ParseRefs([]byte(out))
	if findRemoteBranchGit(refs, "origin/main") == nil {
		t.Fatalf("origin/main missing from %q", remoteBranchNames(refs))
	}
	if findRemoteBranchGit(refs, "origin/HEAD") != nil {
		t.Fatalf("six-field origin/HEAD is listed: %q", remoteBranchNames(refs))
	}
}
