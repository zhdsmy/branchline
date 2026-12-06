package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// stashPatchBaseRepo builds a repository whose main branch holds the files
// the stash fixture modifies: tracked.txt edited in place, deleted.txt
// removed, binary.bin replaced with binary bytes, and the space and
// non-ASCII files tracked.
func stashPatchBaseRepo(t *testing.T) string {
	t.Helper()
	dir := initRepo(t)
	writeFile(t, dir, "tracked.txt", "base tracked\nline two\n")
	writeFile(t, dir, "deleted.txt", "to be removed\n")
	writeFileBytes(t, filepath.Join(dir, "binary.bin"), []byte{'B', 'A', 'S', 'E', 0x00, 0x01, 0x02, 'e', 'n', 'd', 0x00, 0xff})
	writeFile(t, dir, "with space.txt", "space base\n")
	writeFile(t, dir, "héllo wörld.txt", "nonascii base\n")
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	return dir
}

// stashPatchFixture pushes one stash over the base repository covering every
// file shape the patch must carry: a tracked modification, a file added
// through the index, a deletion, binary bytes, names with spaces and
// non-ASCII characters, and untracked files of a push with -u. It returns
// the stash commit hash.
func stashPatchFixture(t *testing.T, dir string) string {
	t.Helper()
	writeFile(t, dir, "tracked.txt", "stashed tracked\nline two\n")
	writeFile(t, dir, "staged.txt", "staged new file\n")
	writeFile(t, dir, "with space.txt", "space stashed\n")
	writeFile(t, dir, "héllo wörld.txt", "nonascii stashed\n")
	writeFileBytes(t, filepath.Join(dir, "binary.bin"), []byte{'S', 'T', 'A', 'S', 'H', 0x00, 0xfe, 0xfd, 'b', 'i', 'n', 0x00, 0x01})
	if err := os.Remove(filepath.Join(dir, "deleted.txt")); err != nil {
		t.Fatalf("remove deleted.txt: %v", err)
	}
	gitRun(t, dir, "add", "staged.txt")
	writeFile(t, dir, "untracked.txt", "untracked bytes\n")
	writeFileBytes(t, filepath.Join(dir, "untracked bin.dat"), []byte{0x00, 0x55, 0xaa, 'u', 'n', 't'})
	gitRun(t, dir, "stash", "push", "-q", "-u", "-m", "covered shapes")
	return strings.TrimSpace(gitOut(t, dir, "rev-parse", "stash@{0}"))
}

// blobMap returns the path to content map of the tree of rev in dir, read
// through ls-tree and cat-file so blob bytes are exact.
func blobMap(t *testing.T, dir, rev string) map[string]string {
	t.Helper()
	out := gitOut(t, dir, "ls-tree", "-rz", rev)
	files := map[string]string{}
	for _, record := range strings.Split(out, "\x00") {
		if record == "" {
			continue
		}
		meta, path, ok := strings.Cut(record, "\t")
		if !ok {
			t.Fatalf("ls-tree record of %s without a tab: %q", rev, record)
		}
		fields := strings.Fields(meta)
		if len(fields) != 3 || fields[1] != "blob" {
			t.Fatalf("ls-tree record of %s is not a blob: %q", rev, record)
		}
		data, err := exec.Command("git", "-C", dir, "cat-file", "blob", fields[2]).Output()
		if err != nil {
			t.Fatalf("cat-file blob %s of %s: %v", fields[2], path, err)
		}
		files[path] = string(data)
	}
	return files
}

// worktreeMap returns the regular files below dir with their contents, .git
// excluded, relative slash paths as keys.
func worktreeMap(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if rel == ".git" || strings.HasPrefix(rel, ".git"+string(filepath.Separator)) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return files
}

func equalFileMaps(a, b map[string]string) (string, bool) {
	for path, want := range a {
		got, ok := b[path]
		if !ok {
			return path + " missing from the actual files", false
		}
		if got != want {
			return path + " content differs", false
		}
	}
	for path := range b {
		if _, ok := a[path]; !ok {
			return path + " present unexpectedly", false
		}
	}
	return "", true
}

func sortedKeys(m map[string]string) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	return keys
}

// The patch of a stash covers its whole content — the tracked changes of
// the worktree commit and the files the untracked commit adds — and applying
// it with git apply onto a clean checkout of the stash's first parent
// reproduces the stashed files exactly, byte for byte.
func TestStashPatchRoundTripAppliesToFirstParent(t *testing.T) {
	dir := stashPatchBaseRepo(t)
	hash := stashPatchFixture(t, dir)
	r := New(&LocalExecutor{Dir: dir})

	patch, err := r.StashPatch(hash)
	if err != nil {
		t.Fatalf("StashPatch: %v", err)
	}
	if strings.TrimSpace(patch) == "" {
		t.Fatal("StashPatch returned an empty patch for a stash full of changes")
	}
	for _, want := range []string{"tracked.txt", "staged.txt", "deleted.txt", "binary.bin", "with space.txt", "untracked.txt", "untracked bin.dat"} {
		if !strings.Contains(patch, want) {
			t.Errorf("patch does not mention %q", want)
		}
	}
	if !strings.Contains(patch, "GIT binary patch") {
		t.Error("patch carries no literal binary patch for the binary files")
	}
	// The non-ASCII name may print C-quoted; the content the diff adds must
	// be readable regardless, so the fixture asserts through the round trip
	// rather than the header spelling.

	// Apply the patch onto a clean checkout of the first parent in a clone:
	// the worktree must end up exactly as the stash content, the worktree
	// commit's tree overlaid with the untracked files.
	base := strings.TrimSpace(gitOut(t, dir, "rev-parse", hash+"^1"))
	clone := filepath.Join(t.TempDir(), "clone")
	gitRun(t, dir, "clone", "-q", dir, clone)
	gitRun(t, clone, "checkout", "-q", base)
	patchFile := filepath.Join(t.TempDir(), "stash.patch")
	if err := os.WriteFile(patchFile, []byte(patch), 0o644); err != nil {
		t.Fatalf("write patch file: %v", err)
	}
	gitRun(t, clone, "apply", "--binary", patchFile)

	want := blobMap(t, dir, hash+"^{tree}")
	untracked := blobMap(t, dir, hash+"^3^{tree}")
	if len(untracked) == 0 {
		t.Fatal("fixture: the stash carries no untracked files")
	}
	for path, content := range untracked {
		if _, taken := want[path]; taken {
			t.Fatalf("fixture: %s is both a tracked and an untracked file of the stash", path)
		}
		want[path] = content
	}
	for _, required := range []string{"tracked.txt", "staged.txt", "binary.bin", "with space.txt", "héllo wörld.txt", "untracked.txt", "untracked bin.dat"} {
		if _, ok := want[required]; !ok {
			t.Fatalf("fixture: the stash carries no %s", required)
		}
	}
	if _, ok := want["deleted.txt"]; ok {
		t.Fatal("fixture: the deletion did not enter the stash")
	}
	got := worktreeMap(t, clone)
	if why, ok := equalFileMaps(want, got); !ok {
		t.Fatalf("applied worktree differs from the stash content: %s\nwant files: %v\ngot files:  %v", why, sortedKeys(want), sortedKeys(got))
	}
}

// A stash saved without -u has no untracked commit: the patch is the
// worktree commit's diff alone, mentioning no untracked file, and a stash
// that carries untracked files only still patches those files into the
// parent checkout.
func TestStashPatchUntrackedInclusion(t *testing.T) {
	t.Run("stash without untracked files", func(t *testing.T) {
		dir := stashPatchBaseRepo(t)
		writeFile(t, dir, "tracked.txt", "stashed\n")
		writeFile(t, dir, "leftalone.txt", "not in the stash\n")
		gitRun(t, dir, "stash", "push", "-q", "-m", "tracked only")
		hash := strings.TrimSpace(gitOut(t, dir, "rev-parse", "stash@{0}"))
		if out := gitOut(t, dir, "rev-list", "--parents", "-n", "1", hash); len(strings.Fields(out)) != 3 {
			t.Fatalf("fixture: a stash without -u has %d parents in %q, want exactly two", len(strings.Fields(out))-1, out)
		}
		r := New(&LocalExecutor{Dir: dir})

		patch, err := r.StashPatch(hash)
		if err != nil {
			t.Fatalf("StashPatch: %v", err)
		}
		if !strings.Contains(patch, "tracked.txt") {
			t.Error("patch missing the tracked change")
		}
		if strings.Contains(patch, "leftalone.txt") {
			t.Error("patch mentions the untracked file the stash never took")
		}
		if _, err := os.Stat(filepath.Join(dir, "leftalone.txt")); err != nil {
			t.Fatalf("fixture: the untracked file did not survive the push without -u: %v", err)
		}
	})

	t.Run("stash of untracked files only", func(t *testing.T) {
		dir := initRepo(t)
		writeFile(t, dir, "base.txt", "base\n")
		gitRun(t, dir, "add", "base.txt")
		gitRun(t, dir, "commit", "-q", "-m", "base")
		writeFile(t, dir, "only untracked.txt", "carried\n")
		gitRun(t, dir, "stash", "push", "-q", "-u", "-m", "only untracked")
		hash := strings.TrimSpace(gitOut(t, dir, "rev-parse", "stash@{0}"))
		r := New(&LocalExecutor{Dir: dir})

		patch, err := r.StashPatch(hash)
		if err != nil {
			t.Fatalf("StashPatch: %v", err)
		}
		if !strings.Contains(patch, "only untracked.txt") {
			t.Fatalf("patch of an untracked-only stash misses the file:\n%s", patch)
		}

		base := strings.TrimSpace(gitOut(t, dir, "rev-parse", hash+"^1"))
		clone := filepath.Join(t.TempDir(), "clone")
		gitRun(t, dir, "clone", "-q", dir, clone)
		gitRun(t, clone, "checkout", "-q", base)
		patchFile := filepath.Join(t.TempDir(), "stash.patch")
		if err := os.WriteFile(patchFile, []byte(patch), 0o644); err != nil {
			t.Fatalf("write patch file: %v", err)
		}
		gitRun(t, clone, "apply", patchFile)
		got := worktreeMap(t, clone)
		if content, ok := got["only untracked.txt"]; !ok || content != "carried\n" {
			t.Fatalf("applied untracked-only file = %q (present %v)", content, ok)
		}
	})
}

// The patch is plumbing output: the repository's diff configuration — a
// prefix override, mnemonic prefixes, forced color, a failing external diff
// and a textconv — must not change a byte of it, while the same settings
// provably rewrite or kill the porcelain diff the user sees.
func TestStashPatchIndependentOfDiffConfig(t *testing.T) {
	dir := stashPatchBaseRepo(t)
	hash := stashPatchFixture(t, dir)
	r := New(&LocalExecutor{Dir: dir})

	before, err := r.StashPatch(hash)
	if err != nil {
		t.Fatalf("StashPatch before configuring: %v", err)
	}

	gitRun(t, dir, "config", "diff.noprefix", "true")
	gitRun(t, dir, "config", "diff.mnemonicPrefix", "true")
	gitRun(t, dir, "config", "color.ui", "always")
	failScript := filepath.Join(dir, "fail-diff.sh")
	writeFile(t, dir, "fail-diff.sh", "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(failScript, 0o755); err != nil {
		t.Fatalf("chmod failing diff script: %v", err)
	}
	gitRun(t, dir, "config", "diff.external", failScript)
	tcScript := filepath.Join(dir, "textconv.sh")
	writeFile(t, dir, "textconv.sh", "#!/bin/sh\nprintf 'TEXTCONV-SENTINEL\\n'\n")
	if err := os.Chmod(tcScript, 0o755); err != nil {
		t.Fatalf("chmod textconv script: %v", err)
	}
	gitRun(t, dir, "config", "diff.txtconv.textconv", tcScript)
	writeFile(t, dir, ".gitattributes", "*.txt diff=txtconv\n")

	// The positive control: the porcelain diff honors the same configuration,
	// dying on the failing external program, so the settings are live.
	if out, err := exec.Command("git", "-C", dir, "diff", hash+"^1", hash).CombinedOutput(); err == nil {
		t.Fatalf("porcelain git diff survived the failing diff.external — the configuration did not land:\n%s", out)
	}
	// The textconv is live the same way: a porcelain diff asked for it shows
	// the sentinel instead of the file content. The external diff goes first,
	// so the control can see the content at all.
	gitRun(t, dir, "config", "--unset", "diff.external")
	conv := exec.Command("git", "-C", dir, "diff", "--textconv", hash+"^1", hash)
	if convOut, convErr := conv.Output(); convErr != nil || !strings.Contains(string(convOut), "TEXTCONV-SENTINEL") {
		t.Fatalf("porcelain git diff --textconv did not apply the configured textconv (err %v):\n%s", convErr, convOut)
	}
	gitRun(t, dir, "config", "diff.external", failScript)

	after, err := r.StashPatch(hash)
	if err != nil {
		t.Fatalf("StashPatch with hostile diff configuration: %v", err)
	}
	if after != before {
		t.Fatalf("the patch changed under diff configuration\nbefore head: %q\nafter head:  %q\nbefore %d bytes, after %d bytes",
			firstLineOf(before), firstLineOf(after), len(before), len(after))
	}
	if strings.Contains(after, "TEXTCONV-SENTINEL") {
		t.Fatal("the patch carries textconv output")
	}
	if strings.Contains(after, "\x1b[") {
		t.Fatal("the patch carries color escapes")
	}
}

func firstLineOf(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// A commit with fewer than two parents is no stash: neither an ordinary
// commit nor the root commit reads as one, and the object id has to exist.
func TestStashPatchRejectsNonStashShape(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "base.txt", "base\n")
	gitRun(t, dir, "add", "base.txt")
	gitRun(t, dir, "commit", "-q", "-m", "root commit")
	root := strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD"))
	writeFile(t, dir, "base.txt", "more\n")
	gitRun(t, dir, "add", "base.txt")
	gitRun(t, dir, "commit", "-q", "-m", "second commit")
	second := strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD"))
	r := New(&LocalExecutor{Dir: dir})

	for name, hash := range map[string]string{
		"root commit":     root,
		"ordinary commit": second,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := r.StashPatch(hash); err == nil {
				t.Fatalf("StashPatch(%s) succeeded, want the not-a-stash refusal", name)
			} else if !strings.Contains(err.Error(), "not a stash") {
				t.Fatalf("StashPatch(%s) error = %q, want a not-a-stash wording", name, err)
			}
		})
	}
	if _, err := r.StashPatch("0123456789012345678901234567890123456789"); err == nil {
		t.Fatal("StashPatch of a missing object succeeded")
	}
}

// Only a full hexadecimal object id is a commit the patch can be read from:
// reflog names, short ids, dash-prefixed words and empty input are refused
// before git ever runs, so a hostile string never reaches a command line.
func TestStashPatchRejectsNonHexInputWithoutRunningGit(t *testing.T) {
	for _, input := range []string{"-x", "stash@{0}", "", "  ", "0123abc", strings.Repeat("0123456789abcdef", 3)} {
		ex := &argsRecorder{}
		r := New(ex)
		if _, err := r.StashPatch(input); err == nil {
			t.Errorf("StashPatch(%q) succeeded, want the input refusal", input)
		}
		if ex.args != nil {
			t.Errorf("StashPatch(%q) ran git with args %q, want no command at all", input, ex.args)
		}
	}
}

// StashPatchFileName slugs the stash message the way the commit patch file
// name slugs its subject, without the series number: words keep case, every
// other run becomes a dash, and the name of an empty message is the plain
// fallback.
func TestStashPatchFileNameTable(t *testing.T) {
	cases := []struct {
		message string
		want    string
	}{
		{"On main: wip login", "stash-On-main-wip-login.patch"},
		{"plain words", "stash-plain-words.patch"},
		{"  padded  ", "stash-padded.patch"},
		{"", "stash-patch.patch"},
		{"   ", "stash-patch.patch"},
		{"dir/move with slash", "stash-dir-move-with-slash.patch"},
		{"résumé über unicode", "stash-r-sum-ber-unicode.patch"},
		{"UPPER lower 123", "stash-UPPER-lower-123.patch"},
	}
	for _, tc := range cases {
		if got := StashPatchFileName(tc.message); got != tc.want {
			t.Errorf("StashPatchFileName(%q) = %q, want %q", tc.message, got, tc.want)
		}
	}
}

// In a SHA-256 repository StashPatch resolves the SHA-256 empty tree for
// the untracked commit rather than assuming SHA-1, rejects a 40-character
// prefix as not a full object id, and produces a patch whose git apply
// reproduces every tracked and untracked file byte for byte.
func TestStashPatchSHA256RoundTrip(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command("git", "init", "-q", "-b", "main", "--object-format=sha256")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("git does not support --object-format=sha256: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	gitRun(t, dir, "config", "user.name", "Ada")
	gitRun(t, dir, "config", "user.email", "ada@example.com")

	writeFile(t, dir, "tracked.txt", "sha256 base\n")
	writeFile(t, dir, "deleted.txt", "remove me\n")
	writeFileBytes(t, filepath.Join(dir, "binary.bin"), []byte{'S', '2', 0x00, 0x01, 0x02})
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "base")

	writeFile(t, dir, "tracked.txt", "sha256 stashed\n")
	writeFile(t, dir, "staged.txt", "staged sha256\n")
	writeFileBytes(t, filepath.Join(dir, "binary.bin"), []byte{'S', '2', 0x00, 0xfe, 0xff})
	if err := os.Remove(filepath.Join(dir, "deleted.txt")); err != nil {
		t.Fatalf("remove deleted.txt: %v", err)
	}
	gitRun(t, dir, "add", "staged.txt")
	writeFile(t, dir, "untracked.txt", "sha256 untracked\n")
	writeFileBytes(t, filepath.Join(dir, "untracked bin.dat"), []byte{0x00, 0x77, 0x88, 's'})
	gitRun(t, dir, "stash", "push", "-q", "-u", "-m", "sha256 stash")

	hash := strings.TrimSpace(gitOut(t, dir, "rev-parse", "stash@{0}"))
	if len(hash) != 64 {
		t.Fatalf("fixture: stash hash %q length = %d, want 64", hash, len(hash))
	}

	r := New(&LocalExecutor{Dir: dir})
	if _, err := r.StashPatch(hash[:40]); err == nil {
		t.Fatal("StashPatch accepted a 40-digit abbreviation of a SHA-256 commit")
	}
	patch, err := r.StashPatch(hash)
	if err != nil {
		t.Fatalf("StashPatch(sha256): %v", err)
	}
	if !strings.Contains(patch, "untracked.txt") || !strings.Contains(patch, "untracked bin.dat") {
		t.Fatalf("SHA-256 stash patch missing untracked files:\n%s", patch)
	}

	base := strings.TrimSpace(gitOut(t, dir, "rev-parse", hash+"^1"))
	clone := filepath.Join(t.TempDir(), "clone")
	gitRun(t, dir, "clone", "-q", dir, clone)
	gitRun(t, clone, "checkout", "-q", base)
	patchFile := filepath.Join(t.TempDir(), "sha256-stash.patch")
	if err := os.WriteFile(patchFile, []byte(patch), 0o644); err != nil {
		t.Fatalf("write patch file: %v", err)
	}
	gitRun(t, clone, "apply", "--binary", patchFile)

	want := blobMap(t, dir, hash+"^{tree}")
	untracked := blobMap(t, dir, hash+"^3^{tree}")
	if len(untracked) == 0 {
		t.Fatal("fixture: SHA-256 stash carries no untracked files")
	}
	for path, content := range untracked {
		want[path] = content
	}
	got := worktreeMap(t, clone)
	if why, ok := equalFileMaps(want, got); !ok {
		t.Fatalf("applied SHA-256 worktree differs from stash content: %s\nwant files: %v\ngot files:  %v", why, sortedKeys(want), sortedKeys(got))
	}
}
