package refview

import "strings"

// folderChild is one entry of a folder: a subfolder or a reference
// leaf. The entries of a folder are in insertion order — the order the first
// member of each sorts into the flat sorted list — so the flattened rows keep
// exactly the order the sort settings chose.
type folderChild[T any] struct {
	folder *folderNode[T]
	leaf   int // index into the sorted slice; valid when folder is nil
}

// folderNode is one folder of the grouping tree: its segment — the
// text its row shows — the slash-joined path from the tree's root that names
// it for its accessible label and stable ID, and its children in insertion
// order.
type folderNode[T any] struct {
	seg      string
	path     string
	children []folderChild[T]
	// count is the number of references in the subtree, direct leaves and
	// the leaves of every nested folder.
	count int
}

// FolderItem is one row of the flattened tree: a folder row, or a
// reference leaf with its index into the sorted slice it came from. Depth is
// the nesting level of the row — 0 at the section's top level — and drives
// the row's indentation.
type FolderItem[T any] struct {
	Folder bool
	Leaf   int
	Depth  int
	Seg    string
	Path   string
	Count  int
}

// sidebarFolderChildOf inserts one reference path segment by segment into
// node, creating folders as the path descends and appending every new entry
// at the end of its parent, which is exactly the first-appearance order of
// the sorted walk.
func folderInsert[T any](node *folderNode[T], segments []string, leaf int) {
	if len(segments) == 1 {
		node.children = append(node.children, folderChild[T]{leaf: leaf})
		return
	}
	seg := segments[0]
	for i := range node.children {
		if child := node.children[i].folder; child != nil && child.seg == seg {
			folderInsert(child, segments[1:], leaf)
			return
		}
	}
	child := &folderNode[T]{seg: seg}
	if node.path == "" {
		child.path = seg
	} else {
		child.path = node.path + "/" + seg
	}
	node.children = append(node.children, folderChild[T]{folder: child})
	folderInsert(child, segments[1:], leaf)
}

// folderCount fills every folder's count bottom-up: the references
// directly inside it plus the counts of its subfolders. The count of the
// tree's root is never read.
func folderCount[T any](node *folderNode[T]) int {
	count := 0
	for i := range node.children {
		if child := node.children[i].folder; child != nil {
			count += folderCount(child)
		} else {
			count++
		}
	}
	node.count = count
	return count
}

// folderFlatten appends the rows of node to out: the node's own row,
// then — only while the folder stays open — the rows of its children, leaf
// references reporting through emit. Items is the flattened form the row
// table builds from; the visible indexes collect the leaves of open folders
// in display order, the list range selections and multi-select counts read.
func folderFlatten[T any](node *folderNode[T], depth int, prefix string, closed map[string]bool,
	items *[]FolderItem[T], visible *[]int, emit func(leaf, depth int)) {
	*items = append(*items, FolderItem[T]{
		Folder: true, Depth: depth, Seg: node.seg, Path: node.path, Count: node.count,
	})
	if closed[prefix+node.path] {
		return
	}
	for _, child := range node.children {
		if child.folder != nil {
			folderFlatten(child.folder, depth+1, prefix, closed, items, visible, emit)
		} else {
			emit(child.leaf, depth+1)
			*visible = append(*visible, child.leaf)
		}
	}
}

// GroupRefs flattens the sorted references into folder and leaf row
// items. len(items) is the number of references — git.Branch or git.Tag —
// and itemName is the name the tree groups: the short name for branches and
// tags, the name without its remote for remote-tracking branches. The items
// are the rows in display order, folder rows standing where their first
// member sorts, collapsed folders cutting their subtree out of the leaf rows
// but never out of the row list — the folder row itself always shows. The
// second return value is the indexes of the visible references, in display
// order: hidden references of collapsed folders are not in it.
func GroupRefs[T any](items []T, itemName func(T) string, prefix string, closed map[string]bool) ([]FolderItem[T], []int) {
	root := &folderNode[T]{}
	for i, item := range items {
		segments := strings.Split(itemName(item), "/")
		folderInsert(root, segments, i)
	}
	folderCount(root)
	var rows []FolderItem[T]
	var visible []int
	emit := func(leaf, depth int) {
		rows = append(rows, FolderItem[T]{Leaf: leaf, Depth: depth})
	}
	for _, child := range root.children {
		if child.folder != nil {
			folderFlatten(child.folder, 0, prefix, closed, &rows, &visible, emit)
		} else {
			emit(child.leaf, 0)
			visible = append(visible, child.leaf)
		}
	}
	return rows, visible
}

// LastSegment is the text a reference row shows: the last slash
// segment of the name. The full name stays the row's accessible label, and
// the rows it shortened carry it as their tooltip, so the shortened text
// never costs the row its identity.
func LastSegment(name string) string {
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		return name[i+1:]
	}
	return name
}

// RefTooltip is the tooltip of a reference row: the full name when
// the row's text is the shortened last segment, empty when the row already
// shows the name whole — a tooltip repeating the visible text is noise.
func RefTooltip(name string) string {
	if LastSegment(name) != name {
		return name
	}
	return ""
}

// FolderIDOf reads the folder path out of a stable folder ID and
// reports the ID's prefix scope: "branches", "tags", or — with the remote
// name split out as well — "remotes". Reference names never hold a colon, so
// the scope prefix and, for remotes, the remote name split unambiguously.
func FolderIDOf(id string) (scope, remote, path string) {
	scope, rest, ok := strings.Cut(id, ":")
	if !ok {
		return "", "", ""
	}
	if scope != "remotes" {
		return scope, "", rest
	}
	remote, path, ok = strings.Cut(rest, ":")
	if !ok {
		return "", "", ""
	}
	return scope, remote, path
}
