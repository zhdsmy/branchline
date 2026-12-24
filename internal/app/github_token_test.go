package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/store"
)

// githubTestToken is the obviously fake token the GitHub token tests use.
const githubTestToken = "ghp_" + "000000000000000000000000000000000000"

// fakeSecretStore is a git.SecretStore in memory: the keychain of the tests,
// which never touches the real one. It records every call, and the error
// fields make its writes fail.
type fakeSecretStore struct {
	mu        sync.Mutex
	items     map[string]string
	saves     [][2]string
	deletes   []string
	saveErr   error
	deleteErr error
	onFind    func()
	onSave    func()
}

func newFakeSecretStore() *fakeSecretStore {
	return &fakeSecretStore{items: map[string]string{}}
}

func (f *fakeSecretStore) Find(account string) (string, bool) {
	f.mu.Lock()
	v, ok := f.items[account]
	hook := f.onFind
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return v, ok
}

func (f *fakeSecretStore) Save(account, secret string) error {
	f.mu.Lock()
	hook := f.onSave
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.saveErr != nil {
		return f.saveErr
	}
	f.items[account] = secret
	f.saves = append(f.saves, [2]string{account, secret})
	return nil
}

func (f *fakeSecretStore) Delete(account string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteErr != nil {
		return f.deleteErr
	}
	delete(f.items, account)
	f.deletes = append(f.deletes, account)
	return nil
}

func (f *fakeSecretStore) saved() [][2]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][2]string(nil), f.saves...)
}

func (f *fakeSecretStore) deleted() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.deletes...)
}

// installToken arms the app with the fake keychain, the host the credential
// binds, and — when token is not empty — the keychain item and the saved
// marker, then runs the startup load and drains it.
func installToken(t *testing.T, h *testHarness, fake *fakeSecretStore, hostURL, token string) {
	t.Helper()
	h.app.secrets = fake
	h.app.githubHostURL = hostURL
	if token != "" {
		if err := fake.Save(githubTokenAccount, token); err != nil {
			t.Fatalf("seed fake keychain: %v", err)
		}
		fake.mu.Lock()
		fake.saves = nil
		fake.mu.Unlock()
		s := h.store.Settings()
		s.GitHubToken = true
		if err := h.store.SetSettings(s); err != nil {
			t.Fatalf("seed token marker: %v", err)
		}
	}
	h.app.loadGitHubToken()
	h.drain()
}

// openGitTokenSection opens the Settings window on the Git page and waits
// for its background reads to settle, so the GitHub section renders in its
// final shape.
func openGitTokenSection(t *testing.T, h *testHarness) *ui.Tester {
	t.Helper()
	tt := openCommitGitSettingsTester(t, h)
	clickSettingsTab(t, tt, "Git")
	drainSettings(t, h, tt)
	return tt
}

// Saving a token through the Git page writes it to the keychain, not to the
// settings file: the JSON of the data directory never carries its bytes, the
// marker flips on, and the section switches to its saved shape. Removing
// calls the keychain's delete, flips the marker off, and brings the input
// back.
func TestGitHubTokenSettingsSaveRemoveAndJSON(t *testing.T) {
	h := newTestApp(t)
	fake := newFakeSecretStore()
	h.app.secrets = fake
	h.app.githubHostURL = "https://github.com"
	h.app.loadGitHubToken()
	h.drain()

	tt := openGitTokenSection(t, h)

	// Without a token the section offers the input and the save button.
	if !tt.HasText("GitHub") {
		t.Fatalf("no GitHub section on the Git page; texts=%q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, "GitHub personal access token"); !ok {
		t.Fatalf("no token input; texts=%q", tt.Texts())
	}

	typeInSettingsField(t, tt, "GitHub personal access token", githubTestToken)
	if err := tt.Click("Save Token"); err != nil {
		t.Fatalf("click Save Token: %v; texts=%q", err, tt.Texts())
	}
	drainSettings(t, h, tt)

	saves := fake.saved()
	if len(saves) != 1 || saves[0] != [2]string{githubTokenAccount, githubTestToken} {
		t.Fatalf("keychain saves = %v, want one save of the token under %q", saves, githubTokenAccount)
	}
	if !h.store.Settings().GitHubToken {
		t.Fatal("the token marker did not persist")
	}
	if got := h.app.githubToken; got != githubTestToken {
		t.Fatalf("token in memory = %q, want the saved token", got)
	}
	raw, err := os.ReadFile(h.store.Path())
	if err != nil {
		t.Fatalf("read store file: %v", err)
	}
	if strings.Contains(string(raw), githubTestToken) || strings.Contains(string(raw), "ghp_") {
		t.Fatalf("the store file carries token bytes:\n%s", raw)
	}
	if !tt.HasText("A token is saved.") {
		t.Fatalf("the section does not show the saved state; texts=%q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, "GitHub personal access token"); ok {
		t.Fatal("the token input is still offered although a token is saved")
	}
	if got := githubTokenStateOf(h.app).draft; got != "" {
		t.Fatalf("the draft was not cleared after the save: %q", got)
	}

	if err := tt.Click("Remove Token"); err != nil {
		t.Fatalf("click Remove Token: %v; texts=%q", err, tt.Texts())
	}
	drainSettings(t, h, tt)

	if deleted := fake.deleted(); len(deleted) != 1 || deleted[0] != githubTokenAccount {
		t.Fatalf("keychain deletes = %v, want one delete of %q", deleted, githubTokenAccount)
	}
	if h.store.Settings().GitHubToken {
		t.Fatal("the token marker stayed on after the removal")
	}
	if got := h.app.githubToken; got != "" {
		t.Fatalf("token in memory after removal = %q, want empty", got)
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, "GitHub personal access token"); !ok {
		t.Fatalf("the token input did not come back after the removal; texts=%q", tt.Texts())
	}
	if tt.HasText("A token is saved.") {
		t.Fatal("the saved state survived the removal")
	}
}

// The save button is disabled while the input is empty or holds whitespace
// alone; whitespace inside the token is a validation error and saves
// nothing, while whitespace at the edges is trimmed before saving.
func TestGitHubTokenValidation(t *testing.T) {
	h := newTestApp(t)
	fake := newFakeSecretStore()
	h.app.secrets = fake
	h.app.githubHostURL = "https://github.com"
	h.app.loadGitHubToken()
	h.drain()

	tt := openGitTokenSection(t, h)

	btn, ok := tt.AccessByRole(ui.RoleButton, "Save Token")
	if !ok {
		t.Fatalf("no Save Token button; texts=%q", tt.Texts())
	}
	if !btn.Disabled {
		t.Fatal("Save Token is enabled with an empty input")
	}

	// A token with a space inside is rejected before the keychain.
	typeInSettingsField(t, tt, "GitHub personal access token", "ghp_0000 00000000000000000000000000000000")
	if err := tt.Click("Save Token"); err != nil {
		t.Fatalf("click Save Token with a space inside: %v; texts=%q", err, tt.Texts())
	}
	drainSettings(t, h, tt)
	if !tt.HasText("The token cannot contain spaces or line breaks.") {
		t.Fatalf("no validation error on the page; texts=%q", tt.Texts())
	}
	if len(fake.saved()) != 0 {
		t.Fatalf("the invalid token was saved: %v", fake.saved())
	}
	if h.store.Settings().GitHubToken {
		t.Fatal("the marker flipped for an invalid token")
	}

	// Whitespace at the edges is trimmed: the keychain receives the bare
	// token.
	typeInSettingsField(t, tt, "GitHub personal access token", "  "+githubTestToken+"\t")
	if err := tt.Click("Save Token"); err != nil {
		t.Fatalf("click Save Token with edge whitespace: %v; texts=%q", err, tt.Texts())
	}
	drainSettings(t, h, tt)
	saves := fake.saved()
	if len(saves) != 1 || saves[0][1] != githubTestToken {
		t.Fatalf("keychain saves = %v, want the trimmed token", saves)
	}
}

// An error speaks of the token it was shown for: editing the input takes it
// off the page, for a token that fails validation and for a keychain write
// that failed alike, before another click on Save Token.
func TestGitHubTokenErrorLeavesOnEdit(t *testing.T) {
	h := newTestApp(t)
	fake := newFakeSecretStore()
	fake.saveErr = errors.New("keychain: the item cannot go in")
	h.app.secrets = fake
	h.app.githubHostURL = "https://github.com"
	h.app.loadGitHubToken()
	h.drain()

	tt := openGitTokenSection(t, h)
	const field = "GitHub personal access token"
	for _, tc := range []struct {
		name, token, problem string
	}{
		{"validation", "ghp_0000 0000", "The token cannot contain spaces or line breaks."},
		{"keychain", "ghp_00000000", "Could not save the token to the keychain:"},
	} {
		typeInSettingsField(t, tt, field, tc.token)
		if err := tt.Click("Save Token"); err != nil {
			t.Fatalf("%s: click Save Token: %v; texts=%q", tc.name, err, tt.Texts())
		}
		drainSettings(t, h, tt)
		if !tt.HasText(tc.problem) {
			t.Fatalf("%s: no error on the page; texts=%q", tc.name, tt.Texts())
		}
		tt.Frame()
		if !tt.HasText(tc.problem) {
			t.Fatalf("%s: the error left without an edit; texts=%q", tc.name, tt.Texts())
		}
		typeInSettingsField(t, tt, field, "ghp_1")
		if tt.HasText(tc.problem) {
			t.Errorf("%s: the error is still on the page after an edit; texts=%q", tc.name, tt.Texts())
		}
	}
}

// A failing keychain reports its error — scrubbed of any token bytes — and
// changes nothing: neither the marker nor the memory, on save and on
// removal alike.
func TestGitHubTokenKeychainErrors(t *testing.T) {
	t.Run("save", func(t *testing.T) {
		h := newTestApp(t)
		fake := newFakeSecretStore()
		fake.saveErr = errors.New("keychain: the item cannot go in (" + githubTestToken + ")")
		h.app.secrets = fake
		h.app.githubHostURL = "https://github.com"
		h.app.loadGitHubToken()
		h.drain()

		tt := openGitTokenSection(t, h)
		typeInSettingsField(t, tt, "GitHub personal access token", githubTestToken)
		if err := tt.Click("Save Token"); err != nil {
			t.Fatalf("click Save Token: %v; texts=%q", err, tt.Texts())
		}
		drainSettings(t, h, tt)

		if !tt.HasText("Could not save the token to the keychain:") {
			t.Fatalf("no save error on the page; texts=%q", tt.Texts())
		}
		if h.store.Settings().GitHubToken {
			t.Fatal("the marker flipped although the keychain write failed")
		}
		if got := h.app.githubToken; got != "" {
			t.Fatalf("token in memory after a failed save = %q, want empty", got)
		}
		for _, text := range tt.Texts() {
			if strings.Contains(text, githubTestToken) || strings.Contains(text, "ghp_0000") {
				t.Fatalf("the error text carries token bytes: %q", text)
			}
		}
	})

	t.Run("remove", func(t *testing.T) {
		h := newTestApp(t)
		fake := newFakeSecretStore()
		installToken(t, h, fake, "https://github.com", githubTestToken)
		fake.deleteErr = errors.New("keychain: the item cannot go out (" + githubTestToken + ")")

		tt := openGitTokenSection(t, h)
		if err := tt.Click("Remove Token"); err != nil {
			t.Fatalf("click Remove Token: %v; texts=%q", err, tt.Texts())
		}
		drainSettings(t, h, tt)

		if !tt.HasText("Could not remove the token from the keychain:") {
			t.Fatalf("no remove error on the page; texts=%q", tt.Texts())
		}
		for _, text := range tt.Texts() {
			if strings.Contains(text, githubTestToken) || strings.Contains(text, "ghp_0000") {
				t.Fatalf("the remove error text carries token bytes: %q", text)
			}
		}
		if !h.store.Settings().GitHubToken {
			t.Fatal("the marker flipped although the keychain delete failed")
		}
		if got := h.app.githubToken; got != githubTestToken {
			t.Fatalf("token in memory after a failed removal = %q, want the token", got)
		}
	})
}

// Without a keychain the section says so and offers neither input nor
// buttons.
func TestGitHubTokenKeychainUnavailable(t *testing.T) {
	h := newTestApp(t)
	tt := openGitTokenSection(t, h)

	if !tt.HasText("GitHub") {
		t.Fatalf("no GitHub section; texts=%q", tt.Texts())
	}
	if !tt.HasText("The keychain is not available.") {
		t.Fatalf("the unavailability note is missing; texts=%q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, "GitHub personal access token"); ok {
		t.Fatal("the token input is offered without a keychain")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Save Token"); ok {
		t.Fatal("the save button is offered without a keychain")
	}
}

// At startup the token comes back from the keychain when the marker says it
// was saved: the first sync operation of a local repository binds it. When
// the keychain read fails — for example while locked or after the user
// cancelled a keychain prompt — the marker stays on, this run binds no
// token, and a subsequent startup load binds it once readable.
func TestGitHubTokenStartupLoad(t *testing.T) {
	t.Run("found", func(t *testing.T) {
		repo := newGitRepo(t, "token-startup")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		h := newTestApp(t)
		closeSync(t, h)
		fake := newFakeSecretStore()
		installToken(t, h, fake, "https://github.com", githubTestToken)

		if got := h.app.githubToken; got != githubTestToken {
			t.Fatalf("token in memory after startup = %q, want the keychain token", got)
		}
		if !h.store.Settings().GitHubToken {
			t.Fatal("the marker cleared although the keychain holds the token")
		}
		h.openRepo(repo.StoreRepo())
		h.drain()
		bound, _ := h.app.syncRepo()
		ex, ok := bound.Exec.(*git.LocalExecutor)
		if !ok {
			t.Fatalf("sync executor is %T, want *git.LocalExecutor", bound.Exec)
		}
		if len(ex.Credentials) != 1 {
			t.Fatalf("sync credentials = %+v, want one host binding", ex.Credentials)
		}
		cred := ex.Credentials[0]
		if cred.URL != "https://github.com" || cred.Username != "x-access-token" || cred.Password != githubTestToken {
			t.Fatalf("bound credential = %+v, want the host binding of the token", cred)
		}
	})

	t.Run("read failure keeps the marker and retries next load", func(t *testing.T) {
		repo := newGitRepo(t, "token-retry")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		h := newTestApp(t)
		closeSync(t, h)
		fake := newFakeSecretStore()
		// The marker says a token was saved, but Find fails on the first read
		// (for example, the login keychain was locked).
		h.app.secrets = fake
		h.app.githubHostURL = "https://github.com"
		s := h.store.Settings()
		s.GitHubToken = true
		if err := h.store.SetSettings(s); err != nil {
			t.Fatalf("seed token marker: %v", err)
		}
		h.app.loadGitHubToken()
		h.drain()

		if !h.store.Settings().GitHubToken {
			t.Fatal("the marker cleared on a failed startup keychain read")
		}
		if got := h.app.githubToken; got != "" {
			t.Fatalf("token in memory after failed read = %q, want empty", got)
		}
		h.openRepo(repo.StoreRepo())
		h.drain()
		unbound, _ := h.app.syncRepo()
		if got := unbound.Exec.(*git.LocalExecutor).Credentials; len(got) != 0 {
			t.Fatalf("credentials after failed read = %+v, want empty", got)
		}

		// Once the keychain becomes readable, the next load picks up the token
		// and binds it for sync operations.
		if err := fake.Save(githubTokenAccount, githubTestToken); err != nil {
			t.Fatalf("seed fake keychain for retry: %v", err)
		}
		h.app.loadGitHubToken()
		h.drain()

		if got := h.app.githubToken; got != githubTestToken {
			t.Fatalf("token in memory after retry = %q, want the keychain token", got)
		}
		bound, _ := h.app.syncRepo()
		ex := bound.Exec.(*git.LocalExecutor)
		if len(ex.Credentials) != 1 || ex.Credentials[0].Password != githubTestToken {
			t.Fatalf("credentials after retry = %+v, want the host binding", ex.Credentials)
		}
	})
}

// A stale startup read that finishes after the user saved a newer token
// through Settings → Git is discarded by githubTokenGen and never overwrites
// the newly saved token. While the save is in flight, Save Token stays disabled.
func TestGitHubTokenGenerationProtection(t *testing.T) {
	oldToken := "ghp_" + strings.Repeat("1", 36)
	newToken := "ghp_" + strings.Repeat("2", 36)

	h := newTestApp(t)
	fake := newFakeSecretStore()
	if err := fake.Save(githubTokenAccount, oldToken); err != nil {
		t.Fatalf("seed old token: %v", err)
	}
	fake.mu.Lock()
	fake.saves = nil
	fake.mu.Unlock()
	s := h.store.Settings()
	s.GitHubToken = true
	if err := h.store.SetSettings(s); err != nil {
		t.Fatalf("seed token marker: %v", err)
	}
	h.app.secrets = fake
	h.app.githubHostURL = "https://github.com"

	tt := openGitTokenSection(t, h)

	// Start the startup read and pause it inside Find, before Save runs.
	findStarted := make(chan struct{})
	findRelease := make(chan struct{})
	saveStarted := make(chan struct{})
	saveRelease := make(chan struct{})
	fake.mu.Lock()
	fake.onFind = func() {
		close(findStarted)
		<-findRelease
	}
	fake.onSave = func() {
		close(saveStarted)
		<-saveRelease
	}
	fake.mu.Unlock()

	h.app.loadGitHubToken()
	<-findStarted

	// While Find is still blocked, save a newer token through the Git page.
	typeInSettingsField(t, tt, "GitHub personal access token", newToken)
	if err := tt.Click("Save Token"); err != nil {
		t.Fatalf("click Save Token: %v; texts=%q", err, tt.Texts())
	}
	<-saveStarted
	tt.Frame()
	if btn, ok := tt.AccessByRole(ui.RoleButton, "Save Token"); !ok || !btn.Disabled {
		t.Fatalf("Save Token button disabled=%v ok=%v while save is in flight, want disabled", btn.Disabled, ok)
	}

	// Complete Save first and apply its UI callback so githubToken holds newToken.
	close(saveRelease)
	h.queue.RunNext(t)
	tt.Frame()
	if got := h.app.githubToken; got != newToken {
		t.Fatalf("token after save = %q, want %q", got, newToken)
	}

	// Now let the earlier startup Find return oldToken and drain its stale post.
	close(findRelease)
	drainSettings(t, h, tt)

	if got := h.app.githubToken; got != newToken {
		t.Fatalf("stale startup load overwrote token with %q, want %q", got, newToken)
	}
	if !tt.HasText("A token is saved.") {
		t.Fatalf("saved section lost after stale load; texts=%q", tt.Texts())
	}
}

// The credential binds only where it belongs: a local repository's sync
// repositories — interactive and silent alike — carry it, an SSH executor
// never does, and without a token nothing is bound anywhere.
func TestGitHubTokenCredentialAttachment(t *testing.T) {
	token := githubTestToken
	creds := []git.Credential{{URL: "https://github.com", Username: "x-access-token", Password: token}}
	ask := git.NewAskPass(func(string) (string, bool) { return "", false })
	defer ask.Close()

	// ops.RepoWithAskPass arms only the local executor; the SSH executor keeps
	// its askpass but never receives credentials, even when they are given.
	sshRepo := ops.RepoWithAskPass(git.New(&git.SSHExecutor{Host: "devbox", Dir: "/srv/repo"}), ask, creds)
	sshEx, ok := sshRepo.Exec.(*git.SSHExecutor)
	if !ok {
		t.Fatalf("ssh executor copy is %T", sshRepo.Exec)
	}
	if len(sshEx.Credentials) != 0 {
		t.Fatalf("the SSH executor carries credentials %+v", sshEx.Credentials)
	}
	if sshEx.AskPass != ask {
		t.Fatal("the SSH executor lost its askpass")
	}

	localRepo := ops.RepoWithAskPass(git.New(&git.LocalExecutor{Dir: t.TempDir()}), ask, creds)
	localEx, ok := localRepo.Exec.(*git.LocalExecutor)
	if !ok {
		t.Fatalf("local executor copy is %T", localRepo.Exec)
	}
	if len(localEx.Credentials) != 1 || localEx.Credentials[0] != creds[0] {
		t.Fatalf("local executor credentials = %+v, want the token binding", localEx.Credentials)
	}
	bare := ops.RepoWithAskPass(git.New(&git.LocalExecutor{Dir: t.TempDir()}), ask, nil)
	if got := bare.Exec.(*git.LocalExecutor).Credentials; len(got) != 0 {
		t.Fatalf("nil credentials became %+v", got)
	}

	// The app-level paths: a local repository binds through both sync
	// copies, an SSH repository binds nothing, and a run without the token
	// binds nothing either.
	repo := newGitRepo(t, "token-attach")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	h := newTestApp(t)
	closeSync(t, h)
	fake := newFakeSecretStore()
	installToken(t, h, fake, "https://github.com", token)
	h.openRepo(repo.StoreRepo())
	h.drain()

	for _, tc := range []struct {
		name string
		pick func() (*git.Repo, uint64)
	}{
		{"syncRepo", h.app.syncRepo},
		{"silentSyncRepo", h.app.silentSyncRepo},
	} {
		bound, _ := tc.pick()
		ex, ok := bound.Exec.(*git.LocalExecutor)
		if !ok {
			t.Fatalf("%s executor is %T", tc.name, bound.Exec)
		}
		if len(ex.Credentials) != 1 || ex.Credentials[0].Password != token || ex.Credentials[0].URL != "https://github.com" {
			t.Fatalf("%s credentials = %+v, want the token binding", tc.name, ex.Credentials)
		}
	}

	// Without a token in memory the same copies bind nothing.
	h.app.githubToken = ""
	plain, _ := h.app.syncRepo()
	if got := plain.Exec.(*git.LocalExecutor).Credentials; len(got) != 0 {
		t.Fatalf("credentials without a token = %+v", got)
	}

	// Without a keychain (secrets == nil), nothing binds even if githubToken
	// is somehow populated.
	h.app.githubToken = token
	h.app.secrets = nil
	if got := h.app.tokenCredentials(); len(got) != 0 {
		t.Fatalf("credentials with nil secrets = %+v, want empty", got)
	}

	// An opened SSH repository never receives credentials through syncRepo or
	// silentSyncRepo even while a token is loaded in memory.
	hSSH := newTestApp(t)
	closeSync(t, hSSH)
	installToken(t, hSSH, newFakeSecretStore(), "https://github.com", token)
	hSSH.app.openRepoFn = func(store.Repo) *git.Repo {
		return git.New(&git.SSHExecutor{Host: "devbox", Dir: "/srv/repo", SSH: "/usr/bin/false"})
	}
	hSSH.openRepo(store.Repo{Kind: store.SSH, Host: "devbox", Path: "/srv/repo", Name: "sshrepo"})
	hSSH.drain()
	for _, tc := range []struct {
		name string
		pick func() (*git.Repo, uint64)
	}{
		{"syncRepo", hSSH.app.syncRepo},
		{"silentSyncRepo", hSSH.app.silentSyncRepo},
	} {
		bound, _ := tc.pick()
		ex, ok := bound.Exec.(*git.SSHExecutor)
		if !ok {
			t.Fatalf("SSH %s executor is %T", tc.name, bound.Exec)
		}
		if len(ex.Credentials) != 0 {
			t.Fatalf("SSH %s credentials = %+v, want empty", tc.name, ex.Credentials)
		}
	}
}

// A fetch through the toolbar of a repository whose HTTPS remote needs Basic
// authentication completes without a question when the token is saved: the
// host binding answers through the askpass pipe. Without the token the same
// fetch asks, as it always did.
func TestGitHubTokenFetchEndToEndHTTP(t *testing.T) {
	blockCredentialHelpers(t)
	root := t.TempDir()
	bare := filepath.Join(root, "served.git")

	// Seed the bare repository with two commits; the clone taken between
	// them is behind by the second one, so the fetch has an observable
	// effect. All seeding goes through the file system: no credentials.
	src := newGitRepo(t, "tokensrc")
	src.CommitFile("a.txt", "one\n", "first")
	runGitCommand(t, "", "init", "--bare", "-b", "main", bare)
	src.Git("push", bare, "HEAD:main")
	workDir := filepath.Join(t.TempDir(), "work")
	runGitCommand(t, "", "clone", "-q", bare, workDir)
	second := src.CommitFile("a.txt", "one\ntwo\n", "second")
	src.Git("push", bare, "HEAD:main")

	srv := httpGitServer(t, root, "x-access-token", githubTestToken)
	runGitCommand(t, workDir, "remote", "set-url", "origin", srv.URL+"/served.git")

	t.Run("with the token nobody is asked", func(t *testing.T) {
		h := newTestApp(t)
		closeSync(t, h)
		fake := newFakeSecretStore()
		installToken(t, h, fake, srv.URL, githubTestToken)

		h.openRepo(store.Repo{Kind: store.Local, Path: workDir, Name: "tokenfetch"})
		h.drain()
		clickFetch(t, h)
		h.drain()

		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("fetch with the saved token failed: %v", err)
		}
		if got := strings.TrimSpace(runGitCommand(t, workDir, "rev-parse", "origin/main")); got != second {
			t.Fatalf("origin/main after fetch = %q, want %q", got, second)
		}
		if h.ui.HasText("The remote host requires") {
			t.Fatalf("an askpass dialog appeared although the token answers; texts=%q", h.ui.Texts())
		}
		for _, entry := range h.app.session.Activity.Entries {
			if strings.Contains(entry.Label, githubTestToken) || strings.Contains(entry.Err, githubTestToken) {
				t.Fatalf("activity entry leaked token: label=%q err=%q", entry.Label, entry.Err)
			}
			recs := entryCommands(t, entry)
			for _, rec := range recs {
				for _, field := range []string{rec.Command, strings.Join(rec.Args, " "), rec.Stdout, rec.Stderr} {
					if strings.Contains(field, githubTestToken) || strings.Contains(field, "ghp_0000") {
						t.Fatalf("activity command log leaked token in %q", field)
					}
				}
			}
		}
	})

	t.Run("without the token the question comes", func(t *testing.T) {
		h := newTestApp(t)
		closeSync(t, h)
		fake := newFakeSecretStore()
		h.app.secrets = fake
		h.app.githubHostURL = srv.URL
		h.app.loadGitHubToken()
		h.drain()

		h.openRepo(store.Repo{Kind: store.Local, Path: workDir, Name: "tokenfetchbare"})
		h.drain()
		clickFetch(t, h)
		h.ui.Frame()

		waitAskPass(t, h)
		if err := h.ui.Click("Cancel"); err != nil {
			t.Fatalf("cancel the question: %v; texts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		h.drain()
		if err := h.app.session.ActionErr(); err == nil {
			t.Fatal("the fetch without a token succeeded after its question was cancelled")
		}
	})
}

// Cloning to this Mac from a Basic-authenticated HTTPS remote binds the
// token the same way: no question is asked and the clone lands.
func TestGitHubTokenCloneEndToEndHTTP(t *testing.T) {
	blockCredentialHelpers(t)
	root := t.TempDir()
	bare := filepath.Join(root, "cloneit.git")
	wantHead := newBareCloneSource(t, "cloneit", bare)
	srv := httpGitServer(t, root, "x-access-token", githubTestToken)
	parent := filepath.Join(root, "code")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}

	h := newTestApp(t)
	closeSync(t, h)
	fake := newFakeSecretStore()
	installToken(t, h, fake, srv.URL, githubTestToken)

	openCloneDialog(t, h)
	h.ui.Type(srv.URL + "/cloneit.git")
	h.ui.Frame()
	replaceField(t, h, "Parent Folder", parent)
	if err := h.ui.Click("Clone"); err != nil {
		t.Fatalf("click Clone: %v", err)
	}
	h.ui.Frame()
	h.drain()

	if h.app.cloneUI().open {
		t.Fatalf("the clone dialog stayed open; err %q", h.app.cloneUI().err)
	}
	target := filepath.Join(parent, "cloneit")
	got := strings.TrimSpace(runGitCommand(t, target, "rev-parse", "HEAD"))
	if got != wantHead {
		t.Fatalf("clone HEAD = %q, want %q", got, wantHead)
	}
	if h.ui.HasText("The remote host requires") {
		t.Fatalf("an askpass dialog appeared although the token answers; texts=%q", h.ui.Texts())
	}
}
