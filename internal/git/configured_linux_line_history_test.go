package git_test

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// TestConfiguredLinuxLineHistory checks that Repo.LineHistory over SSH on
// the configured Linux targets — older gits included — parses git log -L
// into exactly the commits the server's own git log -L --format=%H walks,
// following the file across a rename, and that the repository's own diff and
// log configuration does not change the result.
func TestConfiguredLinuxLineHistory(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	workDir := srv.InitRepo(t, "line-history")
	repo := srv.Repo(t, workDir)

	version, err := repo.Version()
	if err != nil {
		t.Fatalf("Version: %v", err)
	}
	t.Logf("remote git: %s", version)

	write := func(path, content string) {
		t.Helper()
		srv.WriteFile(t, workDir, path, []byte(content))
		srv.RunGit(t, workDir, "add", "--", path)
	}
	commit := func(subject string) string {
		t.Helper()
		srv.RunGit(t, workDir, "commit", "-q", "-m", subject)
		return strings.TrimSpace(srv.RunGit(t, workDir, "rev-parse", "HEAD"))
	}

	write("code.txt", "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\n")
	first := commit("create code")
	write("code.txt", "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\nout\n")
	commit("append outside")
	write("code.txt", "l1\nl2\nl3\nline4 changed\nl5\nl6\nl7\nl8\nl9\nl10\nout\ntail\n")
	mixed := commit("edit inside, out and tail")
	write("code.txt", "l1\nl2\nl3\nline4 changed\nl7\nl8\nl9\nl10\nout\ntail\n")
	deleted := commit("delete half the range")
	srv.RunGit(t, workDir, "mv", "code.txt", "moved.txt")
	srv.RunGit(t, workDir, "commit", "-q", "-m", "rename to moved")
	write("moved.txt", "l1\nl2\nl3 edited\nline4 changed\nl7\nl8\nl9\nl10\nout\ntail\n")
	newest := commit("edit inside after rename")

	parseOracle := func(out string) []string {
		var oracle []string
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if len(line) != 40 && len(line) != 64 {
				continue
			}
			hexOnly := true
			for _, c := range line {
				if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
					hexOnly = false
					break
				}
			}
			if hexOnly {
				oracle = append(oracle, line)
			}
		}
		return oracle
	}

	assertLineHistory := func(t *testing.T, note string) []git.LineHistoryCommit {
		t.Helper()
		got, err := repo.LineHistory("moved.txt", 3, 6, "HEAD", 0)
		if err != nil {
			t.Fatalf("%s: LineHistory: %v", note, err)
		}
		oracleOut := srv.RunGit(t, workDir, "log", "-L3,6:moved.txt", "--format=%H", "HEAD")
		oracle := parseOracle(oracleOut)
		if len(oracle) == 0 {
			t.Fatalf("%s: the server's git log -L lists no commits", note)
		}
		if len(got) != len(oracle) {
			t.Fatalf("%s: commits = %d, server oracle = %d", note, len(got), len(oracle))
		}
		for i := range oracle {
			if got[i].Hash != oracle[i] {
				t.Fatalf("%s: commit %d = %q, server oracle = %q", note, i, got[i].Hash, oracle[i])
			}
		}
		return got
	}

	got := assertLineHistory(t, "plain")
	for _, cm := range got {
		wantPath := "moved.txt"
		if cm.Hash == first || cm.Hash == mixed || cm.Hash == deleted {
			wantPath = "code.txt"
		}
		if cm.Path != wantPath {
			t.Errorf("commit %q path = %q, want %q", cm.Subject, cm.Path, wantPath)
		}
		if cm.Patch == "" {
			t.Errorf("commit %q carries no patch", cm.Subject)
		}
		if strings.Contains(cm.Patch, "+tail") || strings.Contains(cm.Patch, "+out") {
			t.Errorf("commit %q patch leaks a change outside the range:\n%s", cm.Subject, cm.Patch)
		}
	}
	if len(got) == 0 || got[0].Hash != newest {
		t.Fatalf("newest commit = %+v, want %s first", got, newest)
	}

	// The repository's own configuration must not change the parse: prefixes
	// replaced or dropped, signatures shown, color forced, full decorations.
	// Each is set in the test repository's own config and removed after.
	for _, cfg := range [][2]string{
		{"log.showSignature", "true"},
		{"diff.noprefix", "true"},
		{"diff.mnemonicPrefix", "true"},
		{"color.ui", "always"},
		{"diff.srcPrefix", "SRC/"},
		{"diff.dstPrefix", "DST/"},
		{"log.decorate", "full"},
	} {
		srv.RunGit(t, workDir, "config", cfg[0], cfg[1])
		gotCfg := assertLineHistory(t, cfg[0]+"="+cfg[1])
		for i := range got {
			if gotCfg[i].Patch != got[i].Patch {
				t.Errorf("%s=%s: commit %d patch differs from baseline", cfg[0], cfg[1], i)
			}
			if gotCfg[i].Path != got[i].Path {
				t.Errorf("%s=%s: commit %d path = %q, want %q", cfg[0], cfg[1], i, gotCfg[i].Path, got[i].Path)
			}
		}
		srv.RunGit(t, workDir, "config", "--unset", cfg[0])
	}

	// A dash-prefixed revision must be guarded by --end-of-options on every
	// supported server git version (git >= 2.24) and rejected as an unknown
	// revision rather than parsed as an option.
	if _, err := repo.LineHistory("moved.txt", 3, 6, "--format=%H", 0); err == nil {
		t.Fatal("dash revision --format=%H succeeded on remote git, want error")
	} else if strings.Contains(err.Error(), "end-of-options") {
		t.Fatalf("remote git rejected --end-of-options: %v", err)
	}

	// A merge commit whose resolution modifies the tracked lines must match
	// the server's own git log -L walk (tolerating empty patch when emitted).
	srv.RunGit(t, workDir, "checkout", "-q", "-b", "merge-side")
	write("moved.txt", "l1\nl2\nl3 side\nline4 changed\nl7\nl8\nl9\nl10\nout\ntail\n")
	commit("side edit line 3")
	srv.RunGit(t, workDir, "checkout", "-q", "main")
	write("moved.txt", "l1\nl2\nl3 edited\nline4 changed\nl7\nl8\nl9\nl10\nout\ntail\nmain-extra\n")
	commit("main extra outside")
	srv.RunGit(t, workDir, "merge", "--no-ff", "--no-commit", "merge-side")
	write("moved.txt", "l1\nl2\nl3 merged\nline4 changed\nl7\nl8\nl9\nl10\nout\ntail\nmain-extra\n")
	commit("merge resolves line 3")
	assertLineHistory(t, "after-merge")
}
