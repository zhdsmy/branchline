package app

import (
	"os"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// settingsLinuxCommitterIdent parses the committer name and email git var
// GIT_COMMITTER_IDENT reports inside the repository on the server — the
// identity git itself settles for the commit — without calling any product
// function.
func settingsLinuxCommitterIdent(t *testing.T, srv *sshtest.Target, repoDir string) (name, email string) {
	t.Helper()
	ident := strings.TrimSpace(srv.RunGit(t, repoDir, "var", "GIT_COMMITTER_IDENT"))
	lt := strings.Index(ident, "<")
	gt := strings.Index(ident, ">")
	if lt < 0 || gt < lt {
		t.Fatalf("server committer ident %q does not read as Name <email>", ident)
	}
	name = strings.TrimSpace(ident[:lt])
	email = strings.TrimSpace(ident[lt+1 : gt])
	if name == "" || email == "" {
		t.Fatalf("server committer ident %q has empty name or email", ident)
	}
	return name, email
}

// Settings on a configured Linux SSH container (sshlab): the Commit page's
// Signed-off-by choice signs server commits off through the real commit box,
// the Git page's custom local git program never disturbs the server's git of
// an SSH repository, and the General page's Fetch all tags checkbox decides
// whether the toolbar Fetch brings the unreachable tag of the server's bare
// remote. Every server-side assertion reads the repository through a second
// SSH channel.
func TestConfiguredLinuxSettings(t *testing.T) {
	t.Run("signoff", func(t *testing.T) {
		// Signed-off-by ticked on the Commit page signs real commits off
		// through the commit box: the server commit's last line is the
		// trailer of the identity git itself settles on the server, and the
		// commit's parent is the HEAD the repository started from.
		repo, srv := configuredLinuxRepo(t)
		isolatedPrefsGitConfig(t)
		parent := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
		wantName, wantEmail := settingsLinuxCommitterIdent(t, srv, repo.Path)

		h := newTestApp(t)
		openSSHRepoThroughSwitcher(t, h, repo)
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("Linux SSH snapshot load failed: %v", err)
		}

		tt := openCommitGitSettingsTester(t, h)
		clickSettingsTab(t, tt, "Commit")
		if err := tt.Click("Add Signed-off-by to commits"); err != nil {
			t.Fatalf("check sign-off: %v; texts=%q", err, tt.Texts())
		}
		tt.Frame()
		if err := tt.Click("Save Commit Settings"); err != nil {
			t.Fatalf("save sign-off: %v; texts=%q", err, tt.Texts())
		}
		tt.Frame()
		if got := h.store.Settings().SignedOffBy; !got {
			t.Fatal("the Signed-off-by choice did not persist")
		}
		reopened, err := store.Open(h.store.Path())
		if err != nil {
			t.Fatalf("reopen store: %v", err)
		}
		if !reopened.Settings().SignedOffBy {
			t.Fatal("Signed-off-by not persisted: reopened store reads it off")
		}

		srv.WriteFile(t, repo.Path, "ssh-signed.txt", []byte("signed\n"))
		h.app.session.Reload()
		h.drain()
		mustClick(t, h, "Stage ssh-signed.txt")
		h.drain()
		typeCommitMessage(t, h, "ssh signed work")
		mustClick(t, h, "Commit")
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("Linux SSH commit failed: %v", err)
		}

		body := srv.RunGit(t, repo.Path, "log", "-1", "--format=%B")
		if n := strings.Count(body, "Signed-off-by:"); n != 1 {
			t.Fatalf("server commit has %d Signed-off-by lines, want 1:\n%s", n, body)
		}
		lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
		if lines[0] != "ssh signed work" {
			t.Fatalf("server commit subject = %q, want %q", lines[0], "ssh signed work")
		}
		wantTrailer := "Signed-off-by: " + wantName + " <" + wantEmail + ">"
		if got := lines[len(lines)-1]; got != wantTrailer {
			t.Fatalf("server commit's last line = %q, want %q", got, wantTrailer)
		}
		if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got == parent {
			t.Fatalf("server HEAD did not advance: still %q", got)
		}
		if got := srv.RunGit(t, repo.Path, "rev-parse", "HEAD^"); got != parent {
			t.Fatalf("server commit's parent = %q, want the original HEAD %q", got, parent)
		}
		if got := srv.RunGit(t, repo.Path, "show", "HEAD:ssh-signed.txt"); got != "signed" {
			t.Fatalf("server committed ssh-signed.txt = %q, want signed", got)
		}
	})

	t.Run("local-git", func(t *testing.T) {
		// A custom local git program saved through the Git page never
		// disturbs the remote one: the wrapper only validates at save time,
		// and a read plus a commit of the open SSH repository afterwards run
		// through the server's git — the wrapper's log stays empty while the
		// server's HEAD advances.
		repo, srv := configuredLinuxRepo(t)
		isolatedPrefsGitConfig(t)

		h := newTestApp(t)
		openSSHRepoThroughSwitcher(t, h, repo)
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("Linux SSH snapshot load failed: %v", err)
		}

		script, logFile := writeGitWrapperScript(t)
		tt := openCommitGitSettingsTester(t, h)
		clickSettingsTab(t, tt, "Git")
		drainSettings(t, h, tt)
		chooseGitInstance(t, tt, gitInstanceCustom)
		typeInSettingsField(t, tt, "Custom Git binary", script)
		if err := tt.Click("Save Git Settings"); err != nil {
			t.Fatalf("save Git settings: %v; texts=%q", err, tt.Texts())
		}
		drainSettings(t, h, tt)

		if got := h.store.Settings().GitPath; got != script {
			t.Fatalf("saved GitPath = %q, want %q", got, script)
		}
		if errText := commitGitState(h.app).saveErr; errText != "" {
			t.Fatalf("unexpected save error: %s", errText)
		}
		// Prove the wrapper logs invocations (save-time --version validation)
		// before clearing the log for the SSH operations.
		if lines := readLogLines(t, logFile); len(lines) == 0 {
			t.Fatal("wrapper log is empty after Save Git Settings: expected save-time validation call")
		}

		// Every wrapper invocation so far was the save-time --version
		// validation. From here the log must stay empty: the SSH repository
		// runs its git on the server.
		if err := os.Truncate(logFile, 0); err != nil {
			t.Fatalf("truncate wrapper log: %v", err)
		}

		// One read: a fresh reload of the repository answers with the
		// server's current HEAD.
		h.app.session.Reload()
		h.drain()
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("Linux SSH reload after the toolchain save failed: %v", err)
		}
		headBefore := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
		if got := h.app.session.Snapshot().Status.Head; got != headBefore {
			t.Fatalf("reloaded snapshot HEAD = %q, want the server's %q", got, headBefore)
		}
		if lines := readLogLines(t, logFile); len(lines) != 0 {
			t.Fatalf("the SSH reload ran through the local wrapper: %q", lines)
		}

		// One commit through the commit box: the server's HEAD advances.
		srv.WriteFile(t, repo.Path, "ssh-toolchain.txt", []byte("toolchain\n"))
		h.app.session.Reload()
		h.drain()
		mustClick(t, h, "Stage ssh-toolchain.txt")
		h.drain()
		typeCommitMessage(t, h, "ssh toolchain commit")
		mustClick(t, h, "Commit")
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("Linux SSH commit failed: %v", err)
		}
		if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got == headBefore {
			t.Fatalf("server HEAD did not advance: still %q", got)
		}
		if got := srv.RunGit(t, repo.Path, "rev-parse", "HEAD^"); got != headBefore {
			t.Fatalf("server commit's parent = %q, want %q", got, headBefore)
		}
		if got := srv.RunGit(t, repo.Path, "log", "-1", "--format=%s"); got != "ssh toolchain commit" {
			t.Fatalf("server commit subject = %q, want %q", got, "ssh toolchain commit")
		}
		if got := srv.RunGit(t, repo.Path, "show", "HEAD:ssh-toolchain.txt"); got != "toolchain" {
			t.Fatalf("server committed ssh-toolchain.txt = %q, want toolchain", got)
		}

		if lines := readLogLines(t, logFile); len(lines) != 0 {
			t.Fatalf("the SSH repository ran through the local wrapper: %q", lines)
		}
	})

	t.Run("fetch-tags", func(t *testing.T) {
		// The toolbar Fetch of the SSH repository honors the Fetch all tags
		// preference of the General settings page for the server's own tag
		// namespace: off, the bare's unreachable tag stays away while the
		// branch updates arrive; ticked on through the real checkbox, the
		// next Fetch brings the tag in pointing at the bare's same object,
		// and the sidebar follows.
		repo, srv := configuredLinuxRepo(t)
		repoDir := repo.Path
		bareDir := srv.InitBareRepo(t, "origin")
		srv.RunGit(t, repoDir, "remote", "add", "origin", bareDir)
		srv.RunGit(t, repoDir, "push", "-u", "origin", "main")
		mainTip, tagged := pushUnreachableTagSSH(t, srv, bareDir)

		h := newTestApp(t)
		closeSync(t, h)
		openSSHRepoThroughSwitcher(t, h, repo)
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("Linux SSH snapshot load failed: %v", err)
		}

		beforeTip := srv.RunGit(t, repoDir, "rev-parse", "origin/main")
		if beforeTip == mainTip {
			t.Fatal("fixture broken: server origin/main already at the peer tip before fetching")
		}

		clickFetch(t, h)
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("first Linux SSH fetch failed: %v", err)
		}
		if got := srv.RunGit(t, repoDir, "rev-parse", "origin/main"); got != mainTip {
			t.Fatalf("after Fetch origin/main = %q, want %q: branch updates must still arrive", got, mainTip)
		}
		if got := srv.RunGit(t, repoDir, "for-each-ref", "refs/tags"); got != "" {
			t.Fatalf("server tags fetched with the preference off: %q", got)
		}
		if remoteRefExists(t, srv, repoDir, "refs/tags/v-unreach") {
			t.Fatal("server refs/tags/v-unreach exists with the preference off")
		}
		if h.ui.HasText("v-unreach") {
			t.Fatalf("tag v-unreach visible in the sidebar with the preference off; texts=%q", h.ui.Texts())
		}

		// Tick the preference through the real General page checkbox: it
		// persists at once, proven against a store reopened from the file.
		tt := openCommitGitSettingsTester(t, h)
		clickSettingsTab(t, tt, "General")
		if err := tt.Click("Fetch all tags"); err != nil {
			t.Fatalf("click Fetch all tags: %v; texts=%q", err, tt.Texts())
		}
		tt.Frame()
		if !h.store.Settings().FetchTags {
			t.Fatal("FetchTags not persisted after checking Fetch all tags")
		}
		reopened, err := store.Open(h.store.Path())
		if err != nil {
			t.Fatalf("reopen store: %v", err)
		}
		if !reopened.Settings().FetchTags {
			t.Fatal("FetchTags not persisted: reopened store reads it off")
		}

		clickFetch(t, h)
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("second Linux SSH fetch failed: %v", err)
		}
		if got := srv.RunGit(t, repoDir, "rev-parse", "refs/tags/v-unreach"); got != tagged {
			t.Fatalf("after Fetch with tags refs/tags/v-unreach = %q, want %q", got, tagged)
		}
		wantTags := srv.RunGit(t, bareDir, "for-each-ref", "refs/tags")
		if wantTags == "" {
			t.Fatal("fixture broken: bare repository has no tags")
		}
		if gotTags := srv.RunGit(t, repoDir, "for-each-ref", "refs/tags"); gotTags != wantTags {
			t.Fatalf("server repo tags = %q, want the bare's %q", gotTags, wantTags)
		}
		if !h.ui.HasText("v-unreach") {
			t.Fatalf("tag v-unreach missing from the sidebar after fetching tags over SSH; texts=%q", h.ui.Texts())
		}
	})
}
