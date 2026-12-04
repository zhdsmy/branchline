package store

// Tests of the repository list recognizing one folder in more than one
// spelling: a local repository listed twice — once through a symbolic link
// or a differently cased path — must hit the entry the list already holds
// instead of adding a second one, and the hit keeps the listed entry's own
// spelling. The filesystem comparison only runs for paths whose last
// element names match without regard to case; everything else compares as
// strings, never touching the disk.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// samePlaceTree builds a folder real/work inside a temporary directory and
// a symbolic link link pointing at real, so real/work and link/work are the
// one folder in two spellings with the same last element.
func samePlaceTree(t *testing.T) (parent, real, link string) {
	t.Helper()
	parent = t.TempDir()
	real = filepath.Join(parent, "real")
	if err := os.MkdirAll(filepath.Join(real, "work"), 0o755); err != nil {
		t.Fatalf("mkdir the real folder: %v", err)
	}
	link = filepath.Join(parent, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatalf("link the real folder: %v", err)
	}
	return parent, real, link
}

// samePlaceStore opens an in-memory store, so a test never touches a file.
func samePlaceStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open("")
	if err != nil {
		t.Fatalf("open an in-memory store: %v", err)
	}
	return s
}

// samePlaceCaseInsensitiveFS reports whether the file system of the
// temporary directory resolves a path whose case is wrong: adding a case
// variant of a path is only the same folder where the file system reads
// both spellings as one.
func samePlaceCaseInsensitiveFS(t *testing.T) bool {
	t.Helper()
	parent := t.TempDir()
	if err := os.Mkdir(filepath.Join(parent, "CaseProbe"), 0o755); err != nil {
		t.Fatalf("mkdir the case probe: %v", err)
	}
	_, err := os.Stat(filepath.Join(parent, "caseprobe"))
	return err == nil
}

// A folder added through a symbolic link after its real path — or the other
// way round — hits the entry the list already holds: the list keeps one
// entry with the first spelling it knew, under the entry's own ID.
func TestAddSymlinkSpellingKeepsListedPath(t *testing.T) {
	_, real, link := samePlaceTree(t)
	first := filepath.Join(real, "work")
	second := filepath.Join(link, "work")
	if first == second {
		t.Fatalf("the fixture collapsed: %q and %q are one string", first, second)
	}

	s := samePlaceStore(t)
	a, err := s.Add(Repo{Kind: Local, Path: first})
	if err != nil {
		t.Fatalf("add the real spelling: %v", err)
	}
	b, err := s.Add(Repo{Kind: Local, Path: second})
	if err != nil {
		t.Fatalf("add the link spelling: %v", err)
	}
	if b.ID != a.ID {
		t.Fatalf("the link spelling added a new entry: ids %q and %q", a.ID, b.ID)
	}
	repos := s.Repos()
	if len(repos) != 1 {
		t.Fatalf("the list holds %d entries, want the one repository once: %+v", len(repos), repos)
	}
	if repos[0].Path != first {
		t.Fatalf("the listed path = %q, want the original spelling %q", repos[0].Path, first)
	}
	if b.Path != first {
		t.Fatalf("the returned repository's path = %q, want the listed spelling %q", b.Path, first)
	}

	// The other way round: listed through the link first, re-added at the
	// real path — the link spelling stays.
	s2 := samePlaceStore(t)
	c, err := s2.Add(Repo{Kind: Local, Path: second})
	if err != nil {
		t.Fatalf("add the link spelling: %v", err)
	}
	d, err := s2.Add(Repo{Kind: Local, Path: first})
	if err != nil {
		t.Fatalf("add the real spelling: %v", err)
	}
	if d.ID != c.ID {
		t.Fatalf("the real spelling added a new entry: ids %q and %q", c.ID, d.ID)
	}
	repos2 := s2.Repos()
	if len(repos2) != 1 {
		t.Fatalf("the list holds %d entries, want the one repository once: %+v", len(repos2), repos2)
	}
	if repos2[0].Path != second {
		t.Fatalf("the listed path = %q, want the original spelling %q", repos2[0].Path, second)
	}
}

// A path whose spelling differs from the listed one only in case is the
// same folder wherever the file system itself reads it so — the default on
// this machine — and hits the listed entry; where the file system
// distinguishes case the spellings are genuinely different folders and the
// test does not apply.
func TestAddCaseSpellingKeepsListedPath(t *testing.T) {
	if !samePlaceCaseInsensitiveFS(t) {
		t.Skip("the file system distinguishes case, so differently cased paths are different folders")
	}
	parent := t.TempDir()
	work := filepath.Join(parent, "UPPER", "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatalf("mkdir the folder: %v", err)
	}
	lowered := filepath.Join(parent, "upper", "work")

	s := samePlaceStore(t)
	a, err := s.Add(Repo{Kind: Local, Path: work})
	if err != nil {
		t.Fatalf("add the original spelling: %v", err)
	}
	b, err := s.Add(Repo{Kind: Local, Path: lowered})
	if err != nil {
		t.Fatalf("add the differently cased spelling: %v", err)
	}
	if b.ID != a.ID {
		t.Fatalf("the case spelling added a new entry: ids %q and %q", a.ID, b.ID)
	}
	repos := s.Repos()
	if len(repos) != 1 {
		t.Fatalf("the list holds %d entries, want the one repository once: %+v", len(repos), repos)
	}
	if repos[0].Path != work {
		t.Fatalf("the listed path = %q, want the original spelling %q", repos[0].Path, work)
	}
}

// Two folders that share their last element's name but are genuinely
// different directories are two repositories: the filesystem comparison
// answers they are not one file.
func TestAddSameLeafNameDistinctFolders(t *testing.T) {
	parent := t.TempDir()
	a := filepath.Join(parent, "a", "work")
	b := filepath.Join(parent, "b", "work")
	if err := os.MkdirAll(a, 0o755); err != nil {
		t.Fatalf("mkdir a/work: %v", err)
	}
	if err := os.MkdirAll(b, 0o755); err != nil {
		t.Fatalf("mkdir b/work: %v", err)
	}

	s := samePlaceStore(t)
	first, err := s.Add(Repo{Kind: Local, Path: a})
	if err != nil {
		t.Fatalf("add a/work: %v", err)
	}
	second, err := s.Add(Repo{Kind: Local, Path: b})
	if err != nil {
		t.Fatalf("add b/work: %v", err)
	}
	if second.ID == first.ID {
		t.Fatal("two distinct folders of the same leaf name merged into one entry")
	}
	if len(s.Repos()) != 2 {
		t.Fatalf("the list holds %d entries, want the two repositories: %+v", len(s.Repos()), s.Repos())
	}
}

// A listed entry whose path no longer exists — a renamed-away or unplugged
// folder — compares by its string alone: re-adding another folder of the
// same leaf name neither errors nor panics nor hits the dead entry.
func TestAddNonexistentListedPathComparesVerbatim(t *testing.T) {
	parent := t.TempDir()
	live := filepath.Join(parent, "live", "work")
	if err := os.MkdirAll(live, 0o755); err != nil {
		t.Fatalf("mkdir live/work: %v", err)
	}
	gone := filepath.Join(parent, "gone", "work")

	s := samePlaceStore(t)
	dead, err := s.Add(Repo{Kind: Local, Path: gone})
	if err != nil {
		t.Fatalf("add the never-existing path: %v", err)
	}
	added, err := s.Add(Repo{Kind: Local, Path: live})
	if err != nil {
		t.Fatalf("add the live path: %v", err)
	}
	if added.ID == dead.ID {
		t.Fatal("the live folder hit the entry of a path that does not exist")
	}
	if len(s.Repos()) != 2 {
		t.Fatalf("the list holds %d entries, want the two repositories: %+v", len(s.Repos()), s.Repos())
	}
}

// SSH repositories compare exactly as before: the path alone never merges
// two servers, and one server at one path hits its entry without any
// filesystem comparison of the remote tree.
func TestAddSSHRepositoriesCompareVerbatim(t *testing.T) {
	s := samePlaceStore(t)
	one, err := s.Add(Repo{Kind: SSH, Host: "one.example.test", User: "ada", Port: 22, Path: "/srv/work"})
	if err != nil {
		t.Fatalf("add the first server: %v", err)
	}
	two, err := s.Add(Repo{Kind: SSH, Host: "two.example.test", User: "ada", Port: 22, Path: "/srv/work"})
	if err != nil {
		t.Fatalf("add the second server: %v", err)
	}
	if two.ID == one.ID {
		t.Fatal("two servers at one path merged into one entry")
	}
	again, err := s.Add(Repo{Kind: SSH, Host: "one.example.test", User: "ada", Port: 22, Path: "/srv/work"})
	if err != nil {
		t.Fatalf("re-add the first server: %v", err)
	}
	if again.ID != one.ID {
		t.Fatal("one server at one path did not hit its entry")
	}
	if len(s.Repos()) != 2 {
		t.Fatalf("the list holds %d entries, want the two servers: %+v", len(s.Repos()), s.Repos())
	}
}

// A batch scan add recognizes rows that spell an already listed folder
// through a symbolic link: the linked row is skipped while the rest of the
// batch joins the list.
func TestAddReposBatchSkipsSymlinkSpelling(t *testing.T) {
	parent, real, link := samePlaceTree(t)
	known := filepath.Join(real, "work")

	s := samePlaceStore(t)
	if _, err := s.Add(Repo{Kind: Local, Path: known}); err != nil {
		t.Fatalf("seed the list: %v", err)
	}
	extra := filepath.Join(parent, "extra")
	if err := os.MkdirAll(extra, 0o755); err != nil {
		t.Fatalf("mkdir the extra folder: %v", err)
	}

	n, err := s.AddRepos([]Repo{
		{Kind: Local, Path: filepath.Join(link, "work")},
		{Kind: Local, Path: extra},
	})
	if err != nil {
		t.Fatalf("batch add: %v", err)
	}
	if n != 1 {
		t.Fatalf("the batch added %d repositories, want only the new one", n)
	}
	repos := s.Repos()
	if len(repos) != 2 {
		t.Fatalf("the list holds %d entries, want the known repository and the new one: %+v", len(repos), repos)
	}
	for _, r := range repos {
		if strings.Contains(r.Path, string(filepath.Separator)+"link"+string(filepath.Separator)) {
			t.Fatalf("the link spelling joined the list: %+v", repos)
		}
	}
	if repos[0].Path != known && repos[1].Path != known {
		t.Fatalf("the known spelling %q is gone from %+v", known, repos)
	}
}

// The file system comparison never reaches for entries whose last element
// names a different folder: adding one repository beside twenty differently
// named entries reads only the incoming path and the one entry sharing its
// leaf name — each exactly once — and SSH repositories of the same leaf
// name cost no reads at all.
func TestAddStatsOnlySameLeafNames(t *testing.T) {
	parent := t.TempDir()
	twin := filepath.Join(parent, "twin", "work")
	incoming := filepath.Join(parent, "incoming", "work")
	if err := os.MkdirAll(twin, 0o755); err != nil {
		t.Fatalf("mkdir twin/work: %v", err)
	}
	if err := os.MkdirAll(incoming, 0o755); err != nil {
		t.Fatalf("mkdir incoming/work: %v", err)
	}

	s := samePlaceStore(t)
	var seedPaths []string
	for i := 0; i < 20; i++ {
		seedPaths = append(seedPaths, filepath.Join(parent, fmt.Sprintf("leaf%02d", i)))
	}
	seedPaths = append(seedPaths, twin)
	for _, p := range seedPaths {
		if _, err := s.Add(Repo{Kind: Local, Path: p}); err != nil {
			t.Fatalf("seed %q: %v", p, err)
		}
	}

	var reads []string
	prev := statFile
	statFile = func(path string) (os.FileInfo, error) {
		reads = append(reads, path)
		return prev(path)
	}
	t.Cleanup(func() { statFile = prev })

	if _, err := s.Add(Repo{Kind: Local, Path: incoming}); err != nil {
		t.Fatalf("add incoming/work: %v", err)
	}
	if len(reads) != 2 {
		t.Fatalf("adding beside 20 differently named entries read the disk %d times (%q), want exactly the same-leaf pair", len(reads), reads)
	}
	for _, want := range []string{twin, incoming} {
		found := false
		for _, got := range reads {
			if got == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("the reads %q miss %q", reads, want)
		}
	}
	for _, seed := range seedPaths {
		if seed == twin {
			continue
		}
		for _, got := range reads {
			if got == seed {
				t.Fatalf("a differently named entry %q was read: %q", seed, reads)
			}
		}
	}

	// A server's repository compares without the file system even when its
	// path shares the leaf name of local entries.
	reads = nil
	if _, err := s.Add(Repo{Kind: SSH, Host: "one.example.test", User: "ada", Port: 22, Path: "/srv/work"}); err != nil {
		t.Fatalf("add the server: %v", err)
	}
	if len(reads) != 0 {
		t.Fatalf("adding a server read the disk %d times (%q), want none", len(reads), reads)
	}
}

// Re-adding a repository through a symlink or differently cased leaf keeps
// the entry's custom name, workspace, local settings, and original spelling;
// when the entry still uses its path's default name, a differently cased
// incoming default name does not overwrite it, and a cleaned-path hit avoids
// touching the disk altogether.
func TestAddSymlinkAndCasePreserveCustomMetadata(t *testing.T) {
	_, real, link := samePlaceTree(t)
	listed := filepath.Join(link, "work")
	physical := filepath.Join(real, "work")

	s := samePlaceStore(t)
	first, err := s.Add(Repo{
		Kind:      Local,
		Path:      listed,
		Name:      "Pinned Work",
		Workspace: "Core",
		Local:     RepoSettings{TrustShared: true},
	})
	if err != nil {
		t.Fatalf("seed custom entry: %v", err)
	}

	again, err := s.Add(Repo{Kind: Local, Path: physical, Name: "work"})
	if err != nil {
		t.Fatalf("re-add via physical path: %v", err)
	}
	if again.ID != first.ID || again.Path != listed || again.Name != "Pinned Work" || again.Workspace != "Core" || !again.Local.TrustShared {
		t.Fatalf("re-add changed metadata: got %+v, want ID=%q Path=%q Name=%q Workspace=%q TrustShared=true", again, first.ID, listed, "Pinned Work", "Core")
	}

	// Trailing slash equals the listed path after filepath.Clean and hits
	// without touching the disk.
	var reads []string
	prev := statFile
	statFile = func(path string) (os.FileInfo, error) {
		reads = append(reads, path)
		return prev(path)
	}
	t.Cleanup(func() { statFile = prev })

	cleanedHit, err := s.Add(Repo{Kind: Local, Path: listed + string(filepath.Separator)})
	if err != nil {
		t.Fatalf("re-add with trailing slash: %v", err)
	}
	if cleanedHit.ID != first.ID || cleanedHit.Path != listed {
		t.Fatalf("trailing-slash hit = %+v, want ID=%q Path=%q", cleanedHit, first.ID, listed)
	}
	if len(reads) != 0 {
		t.Fatalf("cleaned-path match read the disk %d times (%q), want 0", len(reads), reads)
	}

	if !samePlaceCaseInsensitiveFS(t) {
		return
	}
	mixedDir := filepath.Join(t.TempDir(), "MixedCase")
	if err := os.MkdirAll(mixedDir, 0o755); err != nil {
		t.Fatalf("mkdir MixedCase: %v", err)
	}
	lowerDir := filepath.Join(filepath.Dir(mixedDir), "mixedcase")
	s2 := samePlaceStore(t)
	orig, err := s2.Add(Repo{Kind: Local, Path: mixedDir})
	if err != nil {
		t.Fatalf("add MixedCase: %v", err)
	}
	readded, err := s2.Add(Repo{Kind: Local, Path: lowerDir, Name: DefaultName(lowerDir)})
	if err != nil {
		t.Fatalf("re-add mixedcase: %v", err)
	}
	if readded.ID != orig.ID || readded.Path != mixedDir || readded.Name != "MixedCase" {
		t.Fatalf("leaf-case re-add = %+v, want ID=%q Path=%q Name=%q", readded, orig.ID, mixedDir, "MixedCase")
	}
}

// A multi-item AddRepos batch compares against the full list without reading
// differently named entries, and its shared Dedupe caches both hits and
// failed stats so every path is read from the disk at most once across the
// whole batch — and across one Add facing multiple same-leaf entries.
func TestAddReposStatsOnlySameLeafAndCachesPerPath(t *testing.T) {
	parent := t.TempDir()
	twinA := filepath.Join(parent, "twinA", "work")
	twinB := filepath.Join(parent, "twinB", "work")
	gone := filepath.Join(parent, "gone", "work")
	batch1 := filepath.Join(parent, "batch1", "work")
	batch2 := filepath.Join(parent, "batch2", "work")
	extra := filepath.Join(parent, "extra", "work")
	realProj := filepath.Join(parent, "real", "proj")
	linkDir := filepath.Join(parent, "link")
	linkProj := filepath.Join(linkDir, "proj")
	uniqueA := filepath.Join(parent, "uniqueA")
	uniqueB := filepath.Join(parent, "uniqueB")
	for _, dir := range []string{twinA, twinB, batch1, batch2, extra, realProj, uniqueA, uniqueB} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %q: %v", dir, err)
		}
	}
	if err := os.Symlink(filepath.Join(parent, "real"), linkDir); err != nil {
		t.Fatalf("symlink real dir: %v", err)
	}

	s := samePlaceStore(t)
	var different []string
	for i := 0; i < 20; i++ {
		p := filepath.Join(parent, fmt.Sprintf("leaf%02d", i))
		different = append(different, p)
		if _, err := s.Add(Repo{Kind: Local, Path: p}); err != nil {
			t.Fatalf("seed %q: %v", p, err)
		}
	}
	for _, p := range []string{twinA, twinB, gone, realProj} {
		if _, err := s.Add(Repo{Kind: Local, Path: p}); err != nil {
			t.Fatalf("seed %q: %v", p, err)
		}
	}

	counts := map[string]int{}
	prev := statFile
	statFile = func(path string) (os.FileInfo, error) {
		counts[path]++
		return prev(path)
	}
	t.Cleanup(func() { statFile = prev })

	added, err := s.AddRepos([]Repo{
		{Kind: Local, Path: batch1},
		{Kind: Local, Path: batch2},
		{Kind: Local, Path: linkProj},
		{Kind: Local, Path: uniqueA},
		{Kind: Local, Path: uniqueB},
		{Kind: SSH, Host: "one.example.test", User: "ada", Port: 22, Path: "/srv/work"},
	})
	if err != nil {
		t.Fatalf("batch AddRepos: %v", err)
	}
	if added != 5 {
		t.Fatalf("batch added %d repositories, want 5 (linkProj skipped)", added)
	}
	for _, p := range append(append([]string(nil), different...), uniqueA, uniqueB, "/srv/work") {
		if counts[p] != 0 {
			t.Fatalf("unrelated or SSH path %q was read %d times, want 0 (all counts=%v)", p, counts[p], counts)
		}
	}
	for p, n := range counts {
		if n > 1 {
			t.Fatalf("path %q was read %d times in one AddRepos batch, want at most 1 (all counts=%v)", p, n, counts)
		}
	}
	for _, want := range []string{twinA, twinB, gone, batch1, batch2, realProj, linkProj} {
		if counts[want] != 1 {
			t.Fatalf("same-leaf path %q read %d times, want 1 (all counts=%v)", want, counts[want], counts)
		}
	}

	// One Add against several same-leaf entries also reads the incoming path
	// at most once.
	counts = map[string]int{}
	if _, err := s.Add(Repo{Kind: Local, Path: extra}); err != nil {
		t.Fatalf("add extra/work: %v", err)
	}
	if counts[extra] != 1 {
		t.Fatalf("incoming path %q read %d times across multiple same-leaf entries, want 1 (all counts=%v)", extra, counts[extra], counts)
	}
	for p, n := range counts {
		if n > 1 {
			t.Fatalf("path %q read %d times in one Add, want at most 1 (all counts=%v)", p, n, counts)
		}
	}
}

// Dedupe.Same rejects mismatched repository kinds without reading the disk,
// treats two distinct missing folders of the same leaf name as different, and
// matches paths equal after filepath.Clean without statting.
func TestDedupeSameDistinctKindsAndMissingPaths(t *testing.T) {
	parent := t.TempDir()
	realDir := filepath.Join(parent, "work")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatalf("mkdir work: %v", err)
	}

	var reads []string
	prev := statFile
	statFile = func(path string) (os.FileInfo, error) {
		reads = append(reads, path)
		return prev(path)
	}
	t.Cleanup(func() { statFile = prev })

	var d Dedupe
	local := Repo{Kind: Local, Path: realDir}
	remote := Repo{Kind: SSH, Host: "box.example.test", Path: realDir}
	if d.Same(local, remote) || d.Same(remote, local) {
		t.Fatal("Local and SSH repositories sharing a path string compared equal")
	}
	if len(reads) != 0 {
		t.Fatalf("cross-kind comparison read the disk %d times (%q), want 0", len(reads), reads)
	}

	if !d.Same(local, Repo{Kind: Local, Path: realDir + string(filepath.Separator)}) {
		t.Fatal("local paths equal after filepath.Clean did not compare equal")
	}
	if len(reads) != 0 {
		t.Fatalf("cleaned-equal paths read the disk %d times (%q), want 0", len(reads), reads)
	}

	goneA := Repo{Kind: Local, Path: filepath.Join(parent, "goneA", "work")}
	goneB := Repo{Kind: Local, Path: filepath.Join(parent, "goneB", "work")}
	if d.Same(goneA, goneB) {
		t.Fatal("two distinct missing paths of the same leaf name compared equal")
	}
}
