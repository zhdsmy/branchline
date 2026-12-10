package refview

import (
	"slices"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// sortNames orders case-insensitively with a case-sensitive tie-break,
// groups the exact main and master branches and the slashed names the way
// each stored value asks, and maps unknown values onto alphabetical.
func TestSortNamesTable(t *testing.T) {
	input := []string{"zeta", "mainly", "Alpha", "beta", "feature/two", "main", "alpha", "master", "release/one"}
	alpha := []string{"Alpha", "alpha", "beta", "feature/two", "main", "mainly", "master", "release/one", "zeta"}
	for _, tc := range []struct {
		order string
		want  []string
	}{
		{"", alpha},
		{"backward", []string{"zeta", "release/one", "master", "mainly", "main", "feature/two", "beta", "alpha", "Alpha"}},
		{"alpha-master-folders", []string{"main", "master", "feature/two", "release/one", "Alpha", "alpha", "beta", "mainly", "zeta"}},
		{"backward-master-folders", []string{"master", "main", "release/one", "feature/two", "zeta", "mainly", "beta", "alpha", "Alpha"}},
		{"alpha-folders", []string{"feature/two", "release/one", "Alpha", "alpha", "beta", "main", "mainly", "master", "zeta"}},
		{"backward-folders", []string{"release/one", "feature/two", "zeta", "master", "mainly", "main", "beta", "alpha", "Alpha"}},
		{"date", alpha},
		{"recent", alpha},
		{"nonsense", alpha},
	} {
		before := slices.Clone(input)
		got := sortNames(input, tc.order)
		if !slices.Equal(got, tc.want) {
			t.Errorf("sortNames order %q = %q, want %q", tc.order, got, tc.want)
		}
		if !slices.Equal(input, before) {
			t.Errorf("sortNames order %q mutated its input: %q, was %q", tc.order, input, before)
		}
		if len(got) == len(input) && len(input) > 0 && &got[0] == &input[0] {
			t.Errorf("sortNames order %q returned the input slice itself", tc.order)
		}
	}
}

// A branch named feature/main is a folder, never part of the master group:
// only a branch named exactly main or master goes first.
func TestSortMasterGroupExactNamesOnly(t *testing.T) {
	got := sortNames([]string{"feature/main", "aaa", "feature/master"}, "alpha-master-folders")
	want := []string{"feature/main", "feature/master", "aaa"}
	if !slices.Equal(got, want) {
		t.Fatalf("sortNames alpha-master-folders = %q, want %q", got, want)
	}
	got = sortNames([]string{"Main", "MASTER", "aaa"}, "alpha-master-folders")
	want = []string{"aaa", "Main", "MASTER"}
	if !slices.Equal(got, want) {
		t.Fatalf("capitalized Main/MASTER must not join the master group: got %q, want %q", got, want)
	}
}

// SortRemoteBranches keys on the branch name without the remote prefix, so
// the slash of the prefix never makes every remote branch a folder.
func TestSortRemoteBranchesStripPrefix(t *testing.T) {
	input := []git.Branch{
		{Name: "origin/alpha", FullName: "refs/remotes/origin/alpha", Remote: "origin"},
		{Name: "up/zzz", FullName: "refs/remotes/up/zzz", Remote: "up"},
		{Name: "origin/release/x", FullName: "refs/remotes/origin/release/x", Remote: "origin"},
	}
	before := slices.Clone(input)
	got := SortRemoteBranches(input, "alpha-folders")
	var names []string
	for _, rb := range got {
		names = append(names, rb.Name)
	}
	want := []string{"origin/release/x", "origin/alpha", "up/zzz"}
	if !slices.Equal(names, want) {
		t.Fatalf("SortRemoteBranches alpha-folders = %q, want %q", names, want)
	}
	if !slices.Equal(input, before) {
		t.Fatalf("SortRemoteBranches mutated its input: %+v, was %+v", input, before)
	}

	gotAlpha := SortRemoteBranches(input, "")
	names = names[:0]
	for _, rb := range gotAlpha {
		names = append(names, rb.Name)
	}
	wantAlpha := []string{"origin/alpha", "origin/release/x", "up/zzz"}
	if !slices.Equal(names, wantAlpha) {
		t.Fatalf("SortRemoteBranches alphabetical = %q, want %q", names, wantAlpha)
	}
}

// SortBranches and SortTags copy before sorting, like sortNames does.
func TestSortTypedCopiesNeverMutateInput(t *testing.T) {
	branches := []git.Branch{{Name: "zeta"}, {Name: "alpha"}, {Name: "main"}}
	branchesBefore := slices.Clone(branches)
	sorted := SortBranches(branches, "")
	if !slices.Equal(branches, branchesBefore) {
		t.Fatalf("SortBranches mutated its input: %+v, was %+v", branches, branchesBefore)
	}
	if sorted[0].Name != "alpha" || sorted[1].Name != "main" || sorted[2].Name != "zeta" {
		t.Fatalf("SortBranches alphabetical = %+v", sorted)
	}

	tags := []git.Tag{{Name: "v2"}, {Name: "nightly"}}
	tagsBefore := slices.Clone(tags)
	sortedTags := SortTags(tags, "backward")
	if !slices.Equal(tags, tagsBefore) {
		t.Fatalf("SortTags mutated its input: %+v, was %+v", tags, tagsBefore)
	}
	if sortedTags[0].Name != "v2" || sortedTags[1].Name != "nightly" {
		t.Fatalf("SortTags backward = %+v", sortedTags)
	}
}

// BenchmarkSort5000 measures one sort of 5000 branch names exercising
// every grouping: mixed case, slashes, and a main in the list.
func BenchmarkSort5000(b *testing.B) {
	names := make([]string, 5000)
	for i := range names {
		switch i % 5 {
		case 0:
			names[i] = "feature/item" + itoa5(i)
		case 1:
			names[i] = "Release/Candidate" + itoa5(i)
		case 2:
			names[i] = "plainbranch" + itoa5(i)
		case 3:
			names[i] = "UPPER" + itoa5(i)
		default:
			names[i] = "lower" + itoa5(i)
		}
	}
	names[0] = "main"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sinkStrings = sortNames(names, "backward-master-folders")
	}
}

var sinkStrings []string

// itoa5 formats i as a zero-padded five digit decimal string.
func itoa5(i int) string {
	var buf [5]byte
	for p := 4; p >= 0; p-- {
		buf[p] = byte('0' + i%10)
		i /= 10
	}
	return string(buf[:])
}
