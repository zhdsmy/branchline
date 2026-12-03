package git

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// hostCredToken is the token the host-level credential tests bind. It is an
// obviously fake value, and it contains "s3cret" so noSecretOnDisk proves
// the bytes never reach a file.
var hostCredToken = "ghp_s3cret" + strings.Repeat("0", 30)

func TestCredentialForHostLevel(t *testing.T) {
	creds := []Credential{{URL: "https://github.com", Username: "x-access-token", Password: hostCredToken}}

	answers := []struct {
		name   string
		prompt string
		want   string
	}{
		{"user name", "Username for 'https://github.com/a/b.git': ", "x-access-token"},
		{"password", "Password for 'https://x-access-token@github.com/a/b.git': ", hostCredToken},
		{"without dot git", "Password for 'https://x-access-token@github.com/a/b': ", hostCredToken},
		{"different owner and repo", "Password for 'https://x-access-token@github.com/other/project': ", hostCredToken},
		{"trailing slash", "Password for 'https://x-access-token@github.com/a/b/': ", hostCredToken},
		{"deep path", "Password for 'https://x-access-token@github.com/org/with/slashes.git': ", hostCredToken},
		{"uppercase host and scheme", "Password for 'HTTPS://x-access-token@GitHub.COM/a/b.git': ", hostCredToken},
		{"embedded username", "Password for 'https://alice@github.com/a/b.git': ", hostCredToken},
		{"non-ASCII path", "Password for 'https://x-access-token@github.com/org/仓库.git': ", hostCredToken},
		{"percent-encoded non-ASCII path", "Password for 'https://x-access-token@github.com/org/%E4%BB%93%E5%BA%93.git': ", hostCredToken},
	}
	for _, tc := range answers {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := credentialFor(creds, tc.prompt)
			if !ok || got != tc.want {
				t.Fatalf("credentialFor(%q) = %q %v, want %q", tc.prompt, got, ok, tc.want)
			}
		})
	}

	// Trailing slashes and host letter case on the credential URL bind the
	// host just the same.
	for _, raw := range []string{"https://github.com/", "https://github.com///", "https://GitHub.COM/"} {
		rooted := []Credential{{URL: raw, Username: "x-access-token", Password: hostCredToken}}
		if got, ok := credentialFor(rooted, "Password for 'https://x-access-token@github.com/a/b.git': "); !ok || got != hostCredToken {
			t.Fatalf("host binding %q answered %q %v, want the token", raw, got, ok)
		}
	}

	// A host binding with an explicit port matches only that exact port.
	ported := []Credential{{URL: "http://127.0.0.1:8080", Username: "x-access-token", Password: hostCredToken}}
	if got, ok := credentialFor(ported, "Password for 'http://x-access-token@127.0.0.1:8080/a/b.git': "); !ok || got != hostCredToken {
		t.Fatalf("port host binding answered %q %v, want the token", got, ok)
	}
	for _, prompt := range []string{
		"Password for 'http://x-access-token@127.0.0.1:8081/a/b.git': ",
		"Password for 'http://x-access-token@127.0.0.1/a/b.git': ",
	} {
		if got, ok := credentialFor(ported, prompt); ok {
			t.Fatalf("port host binding answered %q with %q, want no answer", prompt, got)
		}
	}

	refusals := []struct {
		name   string
		prompt string
	}{
		{"another host", "Password for 'https://x-access-token@example.com/a/b.git': "},
		{"plain http", "Password for 'http://x-access-token@github.com/a/b.git': "},
		{"suffix host", "Password for 'https://x-access-token@examplegithub.com/a/b.git': "},
		{"github as a subdomain", "Password for 'https://x-access-token@github.com.evil.example/a/b.git': "},
		{"github in path", "Password for 'https://x-access-token@evil.example/github.com/a/b.git': "},
		{"gist subdomain", "Password for 'https://x-access-token@gist.github.com/user/1234.git': "},
		{"explicit port", "Password for 'https://x-access-token@github.com:8443/a/b.git': "},
		{"no path", "Password for 'https://x-access-token@github.com': "},
		{"slash only path", "Password for 'https://x-access-token@github.com/': "},
		{"no url", "ada@devbox's password: "},
	}
	for _, tc := range refusals {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			if got, ok := credentialFor(creds, tc.prompt); ok {
				t.Fatalf("credentialFor(%q) answered %q, want no answer", tc.prompt, got)
			}
		})
	}

	// Non-HTTP or malformed credential URLs are ignored by both config and lookup.
	ignored := []Credential{
		{URL: "ssh://github.com", Username: "x-access-token", Password: hostCredToken},
		{URL: "://bad-url", Username: "x-access-token", Password: hostCredToken},
	}
	if cfg := credentialConfig(ignored); len(cfg) != 0 {
		t.Fatalf("non-HTTP credential config = %q, want empty", cfg)
	}
	if _, ok := credentialFor(ignored, "Password for 'https://x-access-token@github.com/a/b.git': "); ok {
		t.Fatal("non-HTTP credential answered an HTTPS prompt")
	}

	// A credential whose URL carries a path is a path binding even on the
	// same host: it answers its own repository only.
	narrow := []Credential{{URL: "https://github.com/owner/repo.git", Username: "x-access-token", Password: hostCredToken}}
	if _, ok := credentialFor(narrow, "Password for 'https://x-access-token@github.com/other/repo.git': "); ok {
		t.Fatal("a path binding answered another repository of the host")
	}
}

// A path binding and a host binding on the same host answer each repository
// with the more specific binding: the path one for its own repository, the
// host one for everything else.
func TestCredentialForPathBindingWinsOverHost(t *testing.T) {
	creds := []Credential{
		{URL: "https://github.com", Username: "x-access-token", Password: hostCredToken},
		{URL: "https://github.com/owner/repo.git", Username: "path-user", Password: "path-secret"},
	}
	got, ok := credentialFor(creds, "Password for 'https://path-user@github.com/owner/repo.git': ")
	if !ok || got != "path-secret" {
		t.Fatalf("own repository answered %q %v, want the path binding", got, ok)
	}
	if got, ok := credentialFor(creds, "Username for 'https://github.com/owner/repo.git': "); !ok || got != "path-user" {
		t.Fatalf("own repository user answered %q %v, want path-user", got, ok)
	}
	got, ok = credentialFor(creds, "Password for 'https://x-access-token@github.com/other/repo.git': ")
	if !ok || got != hostCredToken {
		t.Fatalf("other repository answered %q %v, want the host binding", got, ok)
	}
}

// The configuration of a host-level binding is one group of settings for the
// host, whatever shape of trailing slash the URL was written with: no
// duplicated keys, and never the secret.
func TestCredentialConfigHostLevel(t *testing.T) {
	for _, raw := range []string{"https://github.com", "https://github.com/", "https://github.com///"} {
		t.Run(raw, func(t *testing.T) {
			creds := []Credential{{URL: raw, Username: "x-access-token", Password: hostCredToken}}
			config := credentialConfig(creds)
			helpers, httpPaths, usernames := 0, 0, 0
			for i := 0; i+1 < len(config); i += 2 {
				if config[i] != "-c" {
					t.Fatalf("config entry %d is %q, want -c", i, config[i])
				}
				kv := config[i+1]
				if strings.Contains(kv, hostCredToken) {
					t.Fatalf("the secret is in the configuration %q", kv)
				}
				switch kv {
				case "credential.https://github.com.helper=":
					helpers++
				case "credential.https://github.com.useHttpPath=true":
					httpPaths++
				case "credential.https://github.com.username=x-access-token":
					usernames++
				default:
					t.Fatalf("unexpected configuration entry %q", kv)
				}
			}
			if len(config) == 0 || helpers != 1 || httpPaths != 1 || usernames != 1 {
				t.Fatalf("config %q: helper/useHttpPath/username counts %d/%d/%d, want one each", config, helpers, httpPaths, usernames)
			}
		})
	}
}

// credentialedHTTPServer serves the git repositories inside projectRoot
// through git http-backend, behind Basic authentication of the token
// account: only x-access-token with the right password is let through.
// httptest listens on the loopback interface only.
func credentialedHTTPServer(t *testing.T, projectRoot string) *httptest.Server {
	t.Helper()
	execPathOut, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatalf("git --exec-path: %v", err)
	}
	backend := filepath.Join(strings.TrimSpace(string(execPathOut)), "git-http-backend")
	if st, err := os.Stat(backend); err != nil || st.IsDir() {
		t.Fatalf("no git-http-backend at %s", backend)
	}
	expected := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+hostCredToken))
	handler := &cgi.Handler{
		Path: backend,
		Env: []string{
			"GIT_PROJECT_ROOT=" + projectRoot,
			"GIT_HTTP_EXPORT_ALL=1",
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != expected {
			w.Header().Set("WWW-Authenticate", `Basic realm="repo"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	if !strings.HasPrefix(srv.URL, "http://127.0.0.1:") && !strings.HasPrefix(srv.URL, "http://[::1]:") {
		t.Fatalf("test server listens on %s, want loopback", srv.URL)
	}
	return srv
}

func gitOrFail(t *testing.T, dir string, args ...string) {
	t.Helper()
	full := args
	if dir != "" {
		full = append([]string{"-C", dir}, args...)
	}
	cmd := exec.Command("git", full...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", full, err, out)
	}
}

// initHTTPRemote builds a bare repository seeded with one commit and served
// over the credentialed loopback server, and a clone of it wired to the
// server without a user in the URL. It answers the clone's directory and
// the remote's URL.
func initHTTPRemote(t *testing.T) (dir, remoteURL string, srv *httptest.Server) {
	t.Helper()
	root := t.TempDir()
	bare := filepath.Join(root, "remote.git")
	gitOrFail(t, "", "init", "--bare", "-q", bare)
	// The http-backend serves receive-pack only when the repository allows it.
	gitOrFail(t, bare, "config", "http.receivepack", "true")

	dir = filepath.Join(t.TempDir(), "work")
	gitOrFail(t, "", "clone", "-q", bare, dir)
	gitOrFail(t, dir, "config", "user.name", "Ada")
	gitOrFail(t, dir, "config", "user.email", "ada@example.com")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOrFail(t, dir, "add", "a.txt")
	gitOrFail(t, dir, "commit", "-q", "-m", "first")
	// The seed push goes to the local bare path: no credentials are involved
	// anywhere in the setup, and nothing carries the token before the test
	// itself runs.
	gitOrFail(t, dir, "push", "-q", "origin", "HEAD:main")

	srv = credentialedHTTPServer(t, root)
	remoteURL = srv.URL + "/remote.git"
	gitOrFail(t, dir, "remote", "set-url", "origin", remoteURL)
	return dir, remoteURL, srv
}

// A host-level bound credential answers the questions of a real fetch and a
// real push over loopback HTTP through the askpass pipe alone: nobody is
// asked, and the token never lands on disk. A wrong token fails with git's
// own authentication error, which carries no part of it.
func TestHostCredentialsOverHTTP(t *testing.T) {
	tmp := isolateCredentials(t)
	dir, remoteURL, srv := initHTTPRemote(t)

	r := &recorder{}
	ask := NewAskPass(r.prompt)
	defer ask.Close()
	creds := []Credential{{
		URL:      srv.URL,
		Username: "x-access-token",
		Password: hostCredToken,
	}}
	ex := &LocalExecutor{Dir: dir, AskPass: ask, Credentials: creds}
	if _, err := ex.Run(context.Background(), nil, "fetch", "origin"); err != nil {
		t.Fatalf("fetch with the bound token: %v", err)
	}
	if len(r.asked) != 0 {
		t.Fatalf("the user was asked %q although the host binding answers", r.asked)
	}

	// A second commit pushes through the same credential.
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ex.Run(context.Background(), nil, "add", "b.txt"); err != nil {
		t.Fatalf("add: %v", err)
	}
	if _, err := ex.Run(context.Background(), nil, "commit", "-m", "second"); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if _, err := ex.Run(context.Background(), nil, "push", "origin", "HEAD:main"); err != nil {
		t.Fatalf("push with the bound token: %v", err)
	}
	if len(r.asked) != 0 {
		t.Fatalf("the user was asked %q although the host binding answers", r.asked)
	}
	noSecretOnDisk(t, tmp, dir)

	// The remote URL is what it was: the token never entered the repository
	// configuration.
	if out, err := ex.Run(context.Background(), nil, "remote", "get-url", "origin"); err != nil || strings.TrimSpace(string(out)) != remoteURL {
		t.Fatalf("remote url %q err %v, want %q", out, err, remoteURL)
	}
	if config, err := os.ReadFile(filepath.Join(dir, ".git", "config")); err != nil || strings.Contains(string(config), "ghp_") {
		t.Fatalf("the repository configuration holds the token: %s err %v", config, err)
	}

	// A wrong token never authenticates: git's error says the authentication
	// failed, the user is never asked, and the error carries neither token.
	wrongToken := "ghp_s3cret" + strings.Repeat("9", 30)
	wrong := &LocalExecutor{Dir: dir, AskPass: ask, Credentials: []Credential{{
		URL:      srv.URL,
		Username: "x-access-token",
		Password: wrongToken,
	}}}
	if _, err := wrong.Run(context.Background(), nil, "fetch", "origin"); err == nil {
		t.Fatal("fetch with a wrong token succeeded")
	} else {
		if !authFailed(err) {
			t.Fatalf("wrong token error %v does not read as an authentication failure", err)
		}
		for _, fragment := range []string{"ghp_s3cret", strings.Repeat("9", 30)} {
			if strings.Contains(err.Error(), fragment) {
				t.Fatalf("the error %v carries the token fragment %q", err, fragment)
			}
		}
	}
	if len(r.asked) != 0 {
		t.Fatalf("the user was asked %q although the host binding answers, even wrongly", r.asked)
	}
}

// One host-level binding with useHttpPath=true serves every repository of the
// host over real git: different owner/repo paths with or without .git, a
// clone, a submodule remote on the same host, a remote URL carrying a user
// name, a non-ASCII repository path, and a repository whose own credential
// helper returns a wrong password (which the command's -c helper= clears
// without altering .git/config).
func TestHostCredentialsOverHTTPVariations(t *testing.T) {
	isolateCredentials(t)
	root := t.TempDir()

	seedBare := func(relPath, file, body string) {
		bare := filepath.Join(root, relPath)
		if err := os.MkdirAll(filepath.Dir(bare), 0o755); err != nil {
			t.Fatal(err)
		}
		gitOrFail(t, "", "init", "--bare", "-b", "main", "-q", bare)
		work := filepath.Join(t.TempDir(), "seed")
		gitOrFail(t, "", "clone", "-q", bare, work)
		gitOrFail(t, work, "config", "user.name", "Ada")
		gitOrFail(t, work, "config", "user.email", "ada@example.com")
		if err := os.WriteFile(filepath.Join(work, file), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		gitOrFail(t, work, "add", file)
		gitOrFail(t, work, "commit", "-q", "-m", "seed "+file)
		gitOrFail(t, work, "push", "-q", "origin", "HEAD:main")
	}

	seedBare(filepath.Join("org1", "alpha.git"), "alpha.txt", "alpha\n")
	seedBare(filepath.Join("org2", "beta"), "beta.txt", "beta\n")
	seedBare(filepath.Join("org3", "sub.git"), "sub.txt", "sub\n")
	seedBare(filepath.Join("org1", "仓库.git"), "zh.txt", "zh\n")

	execPathOut, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatalf("git --exec-path: %v", err)
	}
	backend := filepath.Join(strings.TrimSpace(string(execPathOut)), "git-http-backend")
	handler := &cgi.Handler{
		Path: backend,
		Env: []string{
			"GIT_PROJECT_ROOT=" + root,
			"GIT_HTTP_EXPORT_ALL=1",
		},
	}
	var userMu sync.Mutex
	var lastUser string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user == "" || pass != hostCredToken {
			w.Header().Set("WWW-Authenticate", `Basic realm="repo"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		userMu.Lock()
		lastUser = user
		userMu.Unlock()
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	r := &recorder{}
	ask := NewAskPass(r.prompt)
	defer ask.Close()
	creds := []Credential{{
		URL:      srv.URL,
		Username: "x-access-token",
		Password: hostCredToken,
	}}

	// 1. Clone repo with .git and a second repo of another owner without .git.
	cloneBase := t.TempDir()
	baseEx := &LocalExecutor{Dir: cloneBase, AskPass: ask, Credentials: creds}
	if _, err := baseEx.Run(context.Background(), nil, "clone", srv.URL+"/org1/alpha.git", "alpha"); err != nil {
		t.Fatalf("clone alpha.git: %v", err)
	}
	if _, err := baseEx.Run(context.Background(), nil, "clone", srv.URL+"/org2/beta", "beta"); err != nil {
		t.Fatalf("clone org2/beta without .git: %v", err)
	}

	// 2. Non-ASCII path repository clones through the same host binding.
	if _, err := baseEx.Run(context.Background(), nil, "clone", srv.URL+"/org1/仓库.git", "zh"); err != nil {
		t.Fatalf("clone non-ASCII path: %v", err)
	}

	// 3. Submodule pointing to another repository on the same host initializes
	// and fetches using the host binding without asking the user.
	alphaDir := filepath.Join(cloneBase, "alpha")
	alphaEx := &LocalExecutor{Dir: alphaDir, AskPass: ask, Credentials: creds}
	if _, err := alphaEx.Run(context.Background(), nil, "submodule", "add", srv.URL+"/org3/sub.git", "mods/sub"); err != nil {
		t.Fatalf("submodule add over HTTP: %v", err)
	}
	if _, err := os.Stat(filepath.Join(alphaDir, "mods", "sub", "sub.txt")); err != nil {
		t.Fatalf("submodule checkout missing sub.txt: %v", err)
	}

	// 4. Remote URL carrying a user name authenticates with that user and the
	// bound token without asking.
	userURL := strings.Replace(srv.URL, "http://", "http://alice@", 1) + "/org1/alpha.git"
	gitOrFail(t, alphaDir, "remote", "set-url", "origin", userURL)
	if _, err := alphaEx.Run(context.Background(), nil, "fetch", "origin"); err != nil {
		t.Fatalf("fetch with embedded username: %v", err)
	}
	userMu.Lock()
	gotUser := lastUser
	userMu.Unlock()
	if gotUser != "alice" {
		t.Fatalf("authenticated user = %q, want alice", gotUser)
	}

	// 5. A repository-local credential helper that would return a wrong
	// password is cleared for the command by -c credential.<host>.helper=,
	// while .git/config keeps the user's helper intact.
	const badHelper = "!f() { echo username=bad; echo password=wrong; }; f"
	gitOrFail(t, alphaDir, "remote", "set-url", "origin", srv.URL+"/org1/alpha.git")
	gitOrFail(t, alphaDir, "config", "credential.helper", badHelper)
	if _, err := alphaEx.Run(context.Background(), nil, "fetch", "origin"); err != nil {
		t.Fatalf("fetch with overriding helper=: %v", err)
	}
	gotHelper, err := alphaEx.Run(context.Background(), nil, "config", "--local", "--get", "credential.helper")
	if err != nil || strings.TrimSpace(string(gotHelper)) != badHelper {
		t.Fatalf("local credential.helper changed to %q (err %v), want untouched %q", gotHelper, err, badHelper)
	}
	if len(r.asked) != 0 {
		t.Fatalf("the user was asked %q across host-binding variations", r.asked)
	}
}

// The redaction of the command log knows the shapes of GitHub tokens: the
// classic and fine-grained personal tokens and the OAuth, user-to-server,
// server-to-server and refresh tokens, each with twenty or more characters
// after its prefix.
func TestRedactGitHubTokens(t *testing.T) {
	exact20 := strings.Repeat("a", 20)
	for _, prefix := range []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_"} {
		in := "fatal: Authentication failed for '" + prefix + exact20 + "'"
		if out := RedactText(in); strings.Contains(out, exact20) || !strings.Contains(out, "[REDACTED]") {
			t.Fatalf("%q redacted as %q", in, out)
		}
	}
	fine20 := "github_pat_" + strings.Repeat("A0", 10)
	if out := RedactText("token is " + fine20 + " here"); strings.Contains(out, fine20) || !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("20-char fine-grained token redacted as %q", out)
	}
	fine := "github_pat_" + strings.Repeat("A0_", 10)
	if out := RedactText("token is " + fine + " here"); strings.Contains(out, fine) || !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("fine-grained token redacted as %q", out)
	}

	// Shorter runs after the prefix, commit hashes, branch names, file paths,
	// tokens of other shapes and ordinary text pass through unchanged.
	for _, in := range []string{
		"ghp_tooshort",
		"ghp_" + strings.Repeat("a", 19),
		"github_pat_short",
		"github_pat_" + strings.Repeat("A", 19),
		"commit 0123456789abcdef0123456789abcdef01234567",
		"sha256 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		"refs/heads/ghp_short_branch",
		"refs/heads/github_pat_login",
		"docs/ghp_notes.md",
		"internal/app/github_pat_helper.go",
		"gitlab-token glpat-" + exact20 + "aa",
		"an ordinary error message, nothing to hide",
		"ghp alone",
	} {
		if out := RedactText(in); out != in {
			t.Fatalf("%q redacted as %q, want unchanged", in, out)
		}
	}

	// The redaction is not anchored: a token inside a longer line goes away,
	// even embedded in a URL, and a multi-line text keeps its line count.
	urlLine := "https://x-access-token:ghp_" + exact20 + "aa@github.com/owner/repo.git"
	if out := RedactText("fetch " + urlLine + " failed"); strings.Contains(out, exact20) {
		t.Fatalf("the token survived inside the URL line %q", out)
	}
	multi := "first ghp_" + exact20 + "aa\nsecond line"
	out := RedactText(multi)
	if strings.Count(out, "\n") != 1 || !strings.Contains(out, "\nsecond line") || strings.Contains(out, exact20) {
		t.Fatalf("multi-line redaction %q", out)
	}

	// Activity command logs, labels, errors and GIT_TRACE stderr output all
	// run through RedactText and drop GitHub tokens.
	tok := "ghp_" + strings.Repeat("Z9", 18)
	traceStderr := "12:34:56.789012 run-command.c:655 trace: run_command: git fetch " + tok + "\n" +
		"12:34:56.789013 http.c:123 trace: fine " + fine
	cl := NewCommandLog()
	cl.Record([]string{"fetch", tok}, []byte("out "+tok), traceStderr, nil)
	recs, _ := cl.Snapshot()
	if len(recs) != 1 {
		t.Fatalf("recorded %d commands, want 1", len(recs))
	}
	for _, field := range []string{recs[0].Command, strings.Join(recs[0].Args, " "), recs[0].Stdout, recs[0].Stderr, BoundActivityLabel("Cloning " + tok), BoundActivityError("failed: " + fine)} {
		if strings.Contains(field, tok) || strings.Contains(field, fine) || strings.Contains(field, "Z9Z9") {
			t.Fatalf("GitHub token leaked in activity field %q", field)
		}
		if !strings.Contains(field, "[REDACTED]") {
			t.Fatalf("activity field %q missing [REDACTED]", field)
		}
	}
}
