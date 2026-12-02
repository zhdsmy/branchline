package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// clgvParseServerVersion parses the numeric release of a server's own
// git --version output inside the test, independent of the product's
// parsing: three numeric fields of the first token after "git version",
// with any vendor suffix or missing patch tolerated the way distribution
// builds print them. Anything else is an error, because the oracle must
// fail loudly rather than silently disagree with the product.
func clgvParseServerVersion(raw string) (major, minor, patch int, err error) {
	line := strings.TrimSpace(raw)
	token := ""
	if strings.HasPrefix(line, "git version ") {
		rest := strings.TrimSpace(line[len("git version "):])
		if fields := strings.Fields(rest); len(fields) > 0 {
			token = fields[0]
		}
	}
	if token == "" {
		return 0, 0, 0, fmt.Errorf("no version token in %q", raw)
	}
	if i := strings.IndexAny(token, "-+"); i >= 0 {
		token = token[:i]
	}
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return 0, 0, 0, fmt.Errorf("fewer than two numeric fields in %q", raw)
	}
	nums := make([]int, 3)
	for i := 0; i < len(parts) && i < 3; i++ {
		field := parts[i]
		// The patch field may end in vendor letters (as in "54.0.windows");
		// keep its leading digits and stop at the first non-digit.
		end := len(field)
		for j := 0; j < len(field); j++ {
			if field[j] < '0' || field[j] > '9' {
				end = j
				break
			}
		}
		if end == 0 {
			return 0, 0, 0, fmt.Errorf("non-numeric field %q in %q", field, raw)
		}
		n := 0
		for _, c := range field[:end] {
			n = n*10 + int(c-'0')
		}
		nums[i] = n
	}
	return nums[0], nums[1], nums[2], nil
}

// clgvServerGitSupport tries a feature flag in a disposable repository on
// the server (created via srv.InitRepo) and reports whether the server's git
// accepts it: the verdict comes from the real exit status and usage error of
// the feature's own command, never from a version threshold. "supported"
// means the command ran; "unsupported" means git refused the option itself.
func clgvServerGitSupport(t *testing.T, srv *sshtest.Target, name string, probe string) string {
	t.Helper()
	dir := srv.InitRepo(t, "clgv-probe-"+name)
	script := "set -eu\nexport GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C\ncd " +
		git.ShellQuote(dir) + "\n" + probe + "\n"
	return strings.TrimSpace(srv.RunShell(t, script))
}

// The version probe of an SSH repository on a configured Linux SSH
// container (sshlab) reads the server's git: the detected version is the
// server's own git --version parsed inside the test, the feature support
// answers agree with what the server's git really does when the options
// are tried, no low-version banner renders, and the repository opens and
// reads normally.
func TestConfiguredLinuxGitVersion(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	// The oracle: the server's own git --version, parsed here in the test.
	rawVersion := srv.RunShell(t, "GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git --version")
	wantMajor, wantMinor, wantPatch, err := clgvParseServerVersion(rawVersion)
	if err != nil {
		t.Fatalf("server git --version %q unparseable: %v", strings.TrimSpace(rawVersion), err)
	}

	// The capability oracles: try the options on the server's real git.
	// git stash push --staged must record a stash of the staged change
	// when it works; git rebase --update-refs HEAD is a no-op rebase of
	// the up-to-date HEAD when it works.
	stashVerdict := clgvServerGitSupport(t, srv, "stash", `
printf 'staged\n' >> a.txt
git add a.txt
errtmp=err.txt
if git stash push --staged -q -m probe 2>"$errtmp"; then
  if [ -n "$(git stash list)" ]; then echo supported; else echo probe-error-empty-stash-list; fi
else
  rc=$?
  if [ "$rc" -eq 129 ] || grep -qi 'unknown option' "$errtmp"; then echo unsupported; else printf 'probe-error-rc-%d:%s\n' "$rc" "$(cat "$errtmp")"; fi
fi
`)
	rebaseVerdict := clgvServerGitSupport(t, srv, "rebase", `
errtmp=err.txt
if git rebase --update-refs HEAD >/dev/null 2>"$errtmp"; then
  echo supported
else
  rc=$?
  if [ "$rc" -eq 129 ] || grep -qi 'unknown option' "$errtmp"; then echo unsupported; else printf 'probe-error-rc-%d:%s\n' "$rc" "$(cat "$errtmp")"; fi
fi
`)
	for name, verdict := range map[string]string{"stash --staged": stashVerdict, "rebase --update-refs": rebaseVerdict} {
		switch verdict {
		case "supported", "unsupported":
		default:
			t.Fatalf("server %s probe broken: %q", name, verdict)
		}
	}
	t.Logf("server git %d.%d.%d: stash --staged=%s, rebase --update-refs=%s", wantMajor, wantMinor, wantPatch, stashVerdict, rebaseVerdict)

	h := newTestApp(t, repo)
	openRepoViaSwitcher(t, h, repo.Name)

	if !h.app.session.Loaded() {
		t.Fatal("configured Linux SSH repository failed to open")
	}
	caps, ok := h.app.session.GitCapabilities()
	if !ok {
		t.Fatal("remote capabilities unverified after the first load")
	}
	if caps.Version.Major != wantMajor || caps.Version.Minor != wantMinor || caps.Version.Patch != wantPatch {
		t.Fatalf("detected remote version = %d.%d.%d, want the server's %d.%d.%d (%q)",
			caps.Version.Major, caps.Version.Minor, caps.Version.Patch, wantMajor, wantMinor, wantPatch, strings.TrimSpace(rawVersion))
	}
	if !caps.MeetsMinimum {
		t.Fatalf("MeetsMinimum = false for supported server git %d.%d.%d", wantMajor, wantMinor, wantPatch)
	}

	// Every sshlab environment's git is at or above the support floor, so
	// no low-version banner may render.
	if h.ui.HasText("is older than 2.25") {
		t.Fatalf("low-version banner rendered for server git %d.%d.%d; texts=%q", wantMajor, wantMinor, wantPatch, h.ui.Texts())
	}
	if h.ui.HasText("Git Version Warning") {
		t.Fatalf("version warning rendered for server git %d.%d.%d; texts=%q", wantMajor, wantMinor, wantPatch, h.ui.Texts())
	}

	// The feature support answers must agree with what the server's git
	// really does, not with any version table.
	if got := h.app.session.SupportsStashStaged(); got != (stashVerdict == "supported") {
		t.Fatalf("SupportsStashStaged = %v, want %v: the server's git %s the option when tried", got, stashVerdict == "supported", stashVerdict)
	}
	if got := h.app.session.SupportsRebaseUpdateRefs(); got != (rebaseVerdict == "supported") {
		t.Fatalf("SupportsRebaseUpdateRefs = %v, want %v: the server's git %s the option when tried", got, rebaseVerdict == "supported", rebaseVerdict)
	}

	// The repository stays usable: History shows the initial commit and
	// the snapshot HEAD is the server's.
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("switch to History: %v", err)
	}
	h.ui.Frame()
	if !h.ui.HasText("initial commit") {
		t.Fatalf("remote commit missing on History; texts=%q", h.ui.Texts())
	}
	wantHead := srv.RunGit(t, repo.Path, "rev-parse", "HEAD")
	if got := h.app.session.Snapshot().Status.Head; got != wantHead {
		t.Fatalf("remote HEAD = %q, want %q", got, wantHead)
	}
}
