package refview

import (
	"slices"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sliceid"
)

// The stored values of the reference sort orders. The zero value of a
// stored setting is alphabetical, so it has no name of its own.
const (
	SortAlphaMasterFolders    = "alpha-master-folders"
	SortBackward              = "backward"
	SortBackwardMasterFolders = "backward-master-folders"
	SortAlphaFolders          = "alpha-folders"
	SortBackwardFolders       = "backward-folders"
)

// SortChoice is one order a section header menu offers: the value the
// store keeps, and the label the menu shows.
type SortChoice struct {
	Value string
	Label string
}

// LocalBranchSortChoices are the orders of the Sort Branches menu of the
// Branches section, in the order the menu shows them.
var LocalBranchSortChoices = []SortChoice{
	{"", "Alphabetically"},
	{SortAlphaMasterFolders, "Alphabetically, master and folders on top"},
	{SortBackward, "Alphabetically backward"},
	{SortBackwardMasterFolders, "Alphabetically backward, master and folders on top"},
}

// RemoteBranchSortChoices are the orders of the Sort Branches menu of the
// Remotes section, in the order the menu shows them.
var RemoteBranchSortChoices = []SortChoice{
	{"", "Alphabetically"},
	{SortAlphaFolders, "Alphabetically, folders on top"},
	{SortBackwardFolders, "Alphabetically backward, folders on top"},
}

// TagSortChoices are the orders of the Sort Tags menu of the Tags section,
// in the order the menu shows them.
var TagSortChoices = []SortChoice{
	{"", "Alphabetically"},
	{SortAlphaFolders, "Alphabetically, folders on top"},
	{SortBackward, "Alphabetically backward"},
	{SortBackwardFolders, "Alphabetically backward, folders on top"},
}

// NormalizeSort maps a stored value that is not one of the choices — a
// leftover of an older version, or a hand-edited store — onto alphabetical,
// without rewriting the stored value itself.
func NormalizeSort(order string, choices []SortChoice) string {
	for _, c := range choices {
		if order == c.Value {
			return order
		}
	}
	return ""
}

// sortSpec is what a stored value means for the comparison: backward
// reverses the direction of the name comparison, master groups the branches
// named exactly main or master ahead of everything else, and folders groups
// names holding a slash ahead of the ones without. Groups never reverse:
// only the names inside them follow the backward direction.
type sortSpec struct {
	backward bool
	master   bool
	folders  bool
}

func sortSpecOf(order string) sortSpec {
	switch order {
	case SortBackward:
		return sortSpec{backward: true}
	case SortAlphaMasterFolders:
		return sortSpec{master: true, folders: true}
	case SortBackwardMasterFolders:
		return sortSpec{backward: true, master: true, folders: true}
	case SortAlphaFolders:
		return sortSpec{folders: true}
	case SortBackwardFolders:
		return sortSpec{backward: true, folders: true}
	default:
		return sortSpec{}
	}
}

// sortKey is what one name compares by, computed once per name before
// sorting so the comparison itself never allocates: the name in lowercase,
// the original name for the case-sensitive tie-break, whether it is exactly
// main or master, and whether it holds a slash.
type sortKey struct {
	lower  string
	name   string
	master bool
	folder bool
}

func sortKeyOf(name string) sortKey {
	return sortKey{
		lower:  strings.ToLower(name),
		name:   name,
		master: name == "main" || name == "master",
		folder: strings.Contains(name, "/"),
	}
}

// compareSortKeys orders two precomputed keys: first by the groups the
// spec asks for, then by the lowercase name, falling back to the original
// name so names differing only in case keep a deterministic order. It
// allocates nothing.
func compareSortKeys(a, b sortKey, spec sortSpec) int {
	if spec.master && a.master != b.master {
		if a.master {
			return -1
		}
		return 1
	}
	if spec.folders && a.folder != b.folder {
		if a.folder {
			return -1
		}
		return 1
	}
	la, lb := a.lower, b.lower
	if la == lb {
		la, lb = a.name, b.name
	}
	cmp := strings.Compare(la, lb)
	if spec.backward {
		return -cmp
	}
	return cmp
}

// keyedItem decorates one item with its comparison key for the sort.
type keyedItem[T any] struct {
	key  sortKey
	item T
}

// sortKeyedRef returns items in the order the stored value asks for, keyed
// on the name keyOf gives each item. The key is computed once per item; the
// comparison reads only the keys. The slice passed in is never changed:
// every caller receives a fresh slice.
func sortKeyedRef[T any](items []T, order string, keyOf func(T) string) []T {
	spec := sortSpecOf(order)
	decorated := make([]keyedItem[T], len(items))
	for i, item := range items {
		decorated[i] = keyedItem[T]{key: sortKeyOf(keyOf(item)), item: item}
	}
	slices.SortStableFunc(decorated, func(x, y keyedItem[T]) int {
		return compareSortKeys(x.key, y.key, spec)
	})
	out := make([]T, len(items))
	for i, d := range decorated {
		out[i] = d.item
	}
	return out
}

// sortNames returns names in the order the stored value asks for. The
// slice passed in is never changed: every caller receives a fresh slice.
func sortNames(names []string, order string) []string {
	return sortKeyedRef(names, order, func(name string) string { return name })
}

// SortBranches returns a copy of branches ordered by the stored value,
// keyed on the short branch name. The snapshot's own slice is never sorted:
// the worker and the other views read it in the order git reported.
func SortBranches(branches []git.Branch, order string) []git.Branch {
	return sortKeyedRef(branches, order, func(br git.Branch) string { return br.Name })
}

// RemoteBranchSortName is the name a remote-tracking branch sorts by: the
// short name without its remote prefix, so origin/release/x orders by
// release/x.
func RemoteBranchSortName(rb git.Branch) string {
	return strings.TrimPrefix(rb.Name, rb.Remote+"/")
}

// SortRemoteBranches returns a copy of branches ordered by the stored
// value, keyed on the branch name without the remote prefix. The snapshot's
// own slice is never sorted.
func SortRemoteBranches(branches []git.Branch, order string) []git.Branch {
	return sortKeyedRef(branches, order, RemoteBranchSortName)
}

// SortTags returns a copy of tags ordered by the stored value. The
// snapshot's own slice is never sorted.
func SortTags(tags []git.Tag, order string) []git.Tag {
	return sortKeyedRef(tags, order, func(tag git.Tag) string { return tag.Name })
}

// SortCache is the one-entry cache of a sorted reference list: the
// snapshot slice and the order it was sorted from, and the sorted copy.
// A hit returns the very slice the first sort produced, so repeated frames
// of an unchanged snapshot and unchanged settings sort nothing.
type SortCache[T any] struct {
	src   []T
	order string
	out   []T
	valid bool
}

// Lookup returns the cached sorted copy when it was made from this very
// snapshot slice and this order.
func (c *SortCache[T]) Lookup(src []T, order string) ([]T, bool) {
	if c.valid && c.order == order && sliceid.Same(c.src, src) {
		return c.out, true
	}
	return nil, false
}

// Store replaces the cache entry with the copy sorted from src and order.
func (c *SortCache[T]) Store(src []T, order string, out []T) {
	c.src = src
	c.order = order
	c.out = out
	c.valid = true
}
