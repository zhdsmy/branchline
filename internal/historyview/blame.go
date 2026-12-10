package historyview

import (
	"container/list"
	"slices"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// BlameCacheMaxFiles and BlameCacheMaxLines bound the in-memory blame
// cache: at most this many files and this many lines in total stay cached,
// and a single file longer than the line cap is never stored at all. They
// are variables so tests can shrink them to exercise eviction with small
// fixtures and restore the originals with their cleanup.
var BlameCacheMaxFiles = 16
var BlameCacheMaxLines = 200000

// blameCacheKey identifies one cached blame result: the full commit hash
// the file was blamed at and the file's path. A blame of one file at one
// commit never changes, so nothing else — no branch, no time — belongs in
// the key.
type blameCacheKey struct {
	commit string
	path   string
}

// blameCacheValue holds one cached blame result.
type blameCacheValue struct {
	lines []git.BlameLine
}

// BlameCache is the app's in-memory cache of finished blame reads,
// keyed by commit hash and path. It lives in memory only: nothing of it is
// ever written to disk.
//
// Entries belong to one repository generation: the generation moving on — a
// repository opening or closing — empties the cache, because a commit hash
// of one repository means nothing in another. The check runs lazily on every
// lookup and store rather than on the generation change itself.
//
// The cache is least-recently-used: every lookup of an entry and every store
// count as a use, and once either cap is exceeded the entry unused the
// longest is dropped first.
//
// Both put and get clone the line slice so the inspector state and the cache
// never share a backing array: any later mutation of blameLines on the UI
// thread cannot corrupt a cached entry.
type BlameCache struct {
	gen     uint64
	entries map[blameCacheKey]*list.Element
	order   *list.List
	lines   int
}

// blameCacheEntry is the payload of one node of the cache's use order:
// the front of the list is the most recently used entry, the back the one
// evicted first.
type blameCacheEntry struct {
	key   blameCacheKey
	value blameCacheValue
}

// prune rolls the cache onto the current repository generation, emptying it
// when the generation moved, and then evicts least-recently-used entries
// until both caps hold again. The entry at the front of the use order —
// the one just stored or just hit — is never evicted: an entry that fits by
// itself must survive its own store, however tight the caps.
func (c *BlameCache) prune(gen uint64) {
	if c.entries == nil {
		c.entries = map[blameCacheKey]*list.Element{}
		c.order = list.New()
		c.gen = gen
		return
	}
	if c.gen != gen {
		clear(c.entries)
		c.order.Init()
		c.lines = 0
		c.gen = gen
		return
	}
	for c.order.Len() > BlameCacheMaxFiles || c.lines > BlameCacheMaxLines {
		back, front := c.order.Back(), c.order.Front()
		if back == nil || back == front {
			break
		}
		entry := back.Value.(blameCacheEntry)
		delete(c.entries, entry.key)
		c.lines -= len(entry.value.lines)
		c.order.Remove(back)
	}
}

// Get looks up the finished blame of path at commit, counting a hit as a use
// of the entry and returning an independent copy of the cached lines. The
// second result is false when nothing is cached — and a cached empty file
// counts as cached (returned as a non-nil empty slice), so callers tell it
// apart by the bool, never by the slice.
func (c *BlameCache) Get(commit, path string, gen uint64) ([]git.BlameLine, bool) {
	c.prune(gen)
	el, ok := c.entries[blameCacheKey{commit: commit, path: path}]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return slices.Clone(el.Value.(blameCacheEntry).value.lines), true
}

// Put stores an independent copy of the finished blame of path at commit. A
// file whose line count exceeds the line cap is never stored — and evicts
// nothing, since it never enters — and storing counts as a use, so the fresh
// entry is the last one eviction would pick.
func (c *BlameCache) Put(commit, path string, lines []git.BlameLine, gen uint64) {
	c.prune(gen)
	if lines == nil || BlameCacheMaxFiles <= 0 || len(lines) > BlameCacheMaxLines {
		return
	}
	key := blameCacheKey{commit: commit, path: path}
	if el, ok := c.entries[key]; ok {
		// A completed read of the same commit and path cannot differ from the
		// entry already cached; keep the first slice and count the store as a
		// use. Subtracting nothing, the line total does not move.
		c.order.MoveToFront(el)
		return
	}
	stored := slices.Clone(lines)
	c.entries[key] = c.order.PushFront(blameCacheEntry{
		key:   key,
		value: blameCacheValue{lines: stored},
	})
	c.lines += len(stored)
	c.prune(gen)
}

// SplitBlameLines cuts the whole content of a file into lines exactly as the
// lines of a blame read them: split at line feeds, the carriage return of a
// CRLF line staying part of the line's text, and nothing after a trailing
// line feed counting as a line. An empty file has no lines.
func SplitBlameLines(content []byte) []git.BlameLine {
	if len(content) == 0 {
		return []git.BlameLine{}
	}
	parts := strings.Split(string(content), "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	lines := make([]git.BlameLine, len(parts))
	for i, text := range parts {
		lines[i] = git.BlameLine{Number: i + 1, Text: text}
	}
	return lines
}

// startFileBlameLoad begins the asynchronous read of the line-by-line blame
// of the inspected file at st.blameRev. The one read first loads the file's
// content at the revision and emits it whole, so the view shows the lines at
// once; then the blame runs incrementally and its hunks fill the commit
// cells in batches of at most one per fileBlameBatchWindow. An empty file
// needs no blame: git blame of it annotates nothing, so the read ends after
// the content without running the blame command.
//
// A revisionless blame — the Local Changes entries pass "HEAD" — pins itself
// to the snapshot's HEAD commit here on the UI thread before the read
// starts: the file's blame at one commit never changes, so the read runs at
// the exact commit and its finished result caches under it, and a HEAD that
// moved on since never poisons a later lookup. The badge keeps showing the
// original "HEAD" either way. Only a snapshot without commits leaves the
// revision unresolved: the read then runs at the literal HEAD and its result
// is never cached.
//
// A cached finished blame of the same file at the same commit needs no read
// at all: the inspector fills from the cache at once, with no progress row
// and no git invocation.
// ResolveBlameRevision pins a revisionless or HEAD blame to head (the
// snapshot's HEAD commit hash) when one exists. An empty head leaves the
// revision as the literal HEAD and marks it uncacheable so it never caches
// under a moving symbolic target.
func ResolveBlameRevision(rev, head string) (at string, cacheable bool) {
	if rev == "" || rev == "HEAD" {
		if head != "" {
			return head, true
		}
		return "HEAD", false
	}
	return rev, true
}
