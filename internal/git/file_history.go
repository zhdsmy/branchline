package git

import (
	"bytes"
	"strconv"
)

// FileHistoryCommit is a commit that changed one file, with the path the
// file had in it. Commits are newest first: Path is the name the file
// carries as this commit becomes its parent, so a commit after a rename
// names the new path and the commits before it the old one. OrigPath is the
// path the file had in the commit's first parent, set exactly when this
// commit renamed it — the pair Path and OrigPath lets a diff of the commit
// read the rename instead of a new file.
type FileHistoryCommit struct {
	Commit
	Path     string
	OrigPath string
}

// fileHistoryEntry is one commit of one segment of the file's walk, with
// the status letter of the name-status entry the walk matched against —
// zero when the commit shows no diff (a merge).
type fileHistoryEntry struct {
	commit  FileHistoryCommit
	status  byte
	origNew [2]string // the rename pair of an R entry, when status is 'R'
}

// FileHistoryLog returns the commits that changed path, following the file
// through renames as git log --follow does: the history of a renamed file
// reaches back past the rename to the commits that changed it under its old
// name. git log --follow does this in one command but pays for it by
// computing a diff of every commit it walks, because the rename detection
// disables the commit graph's changed-path filter; on a large repository a
// single page can cost seconds, once per page and per machine or server.
// The walk here reads it in segments instead: one git log per name the
// file has had, each bounded by the page and able to use the changed-path
// filter, plus one git diff-tree per commit whose entry is an addition —
// the only commits that can have renamed the file onto its current name.
// A page of a file never renamed costs one git log for the page and one
// diff-tree per addition in it; a rename crossed adds one more segment.
func (r *Repo) FileHistoryLog(path string, limit int) ([]FileHistoryCommit, error) {
	if limit <= 0 {
		limit = 100
	}
	var commits []FileHistoryCommit
	start := "HEAD"
	current := path
	for len(commits) < limit {
		segment, err := r.fileHistorySegment(current, start, limit-len(commits))
		if err != nil {
			return nil, err
		}
		if len(segment) == 0 {
			break
		}
		// Walking backwards in time, the first addition of the current name
		// that is really a rename onto it ends the segment: whatever the log
		// lists behind it belongs to an earlier, unrelated file that carried
		// the same name. Every addition is probed, not only the segment's
		// oldest commit — the target name may have been used and deleted
		// before, so the true rename is not necessarily the last addition.
		followPath := ""
		followFrom := ""
		truncate := len(segment)
		for i, e := range segment {
			switch e.status {
			case 'R':
				if e.origNew[1] == current {
					e.commit.OrigPath = e.origNew[0]
					segment[i] = e
					followPath, followFrom, truncate = e.origNew[0], firstParent(e.commit), i+1
				}
			case 'A':
				if len(e.commit.Parents) == 0 {
					// A root commit has no parent to rename the file from.
					continue
				}
				orig, err := r.renameTarget(e.commit.Hash, current)
				if err != nil {
					return nil, err
				}
				if orig != "" {
					e.commit.OrigPath = orig
					segment[i] = e
					followPath, followFrom, truncate = orig, firstParent(e.commit), i+1
				}
			}
			if followPath != "" {
				break
			}
		}
		for _, e := range segment[:truncate] {
			commits = append(commits, e.commit)
		}
		if followPath == "" || followFrom == "" {
			break
		}
		current, start = followPath, followFrom
	}
	return commits, nil
}

func firstParent(c FileHistoryCommit) string {
	if len(c.Parents) == 0 {
		return ""
	}
	return c.Parents[0]
}

// fileHistorySegment reads one leg of the walk: the commits of start's
// ancestry that changed the file under the single name current, newest
// first and at most limit of them, each carrying current as its path.
func (r *Repo) fileHistorySegment(current, start string, limit int) ([]fileHistoryEntry, error) {
	out, err := r.run(slow, "log", "--topo-order", "--decorate=short", "--format="+logFormat, "-z", "--name-status", "-n", strconv.Itoa(limit), start, "--", current)
	if err != nil {
		return nil, err
	}
	return parseFileHistorySegment(out, current), nil
}

// renameTarget reports whether hash renamed a file onto the path current,
// returning the path it had before, by diffing the whole commit against its
// first parent with rename detection at git's default similarity — the same
// detection git log --follow applies. The addition of a file never renamed
// onto current, including one re-created after a deletion, has no rename
// entry ending at current and returns "".
func (r *Repo) renameTarget(hash, current string) (string, error) {
	out, err := r.run(quick, "diff-tree", "-z", "-r", "-M", "--name-status", "--no-commit-id", hash)
	if err != nil {
		return "", err
	}
	for _, e := range parseNameStatusEntries(out) {
		if e[0][0] == 'R' && e[2] == current {
			return e[1], nil
		}
	}
	return "", nil
}

// parseFileHistorySegment parses git log --format=logFormat --name-status -z.
// -z ends the format's terminator and every name-status path with NUL, so
// each record reads as the commit's metadata up to the terminator, then
// NUL-separated status entries: a status letter (with the similarity score
// of a rename or copy), its path, and for a rename or copy the new path as
// well. A merge commit shows no diff, so its entries are empty and the
// commit keeps the segment's path — the name can only change at a rename,
// which always reports both sides.
func parseFileHistorySegment(out []byte, current string) []fileHistoryEntry {
	var entries []fileHistoryEntry
	pos := 0
	for pos < len(out) {
		rel := bytes.IndexByte(out[pos:], 0x1e)
		if rel < 0 {
			break
		}
		meta := string(out[pos : pos+rel+1])
		pos += rel + 1
		// The terminator is NUL under -z, a newline without it; read either.
		if pos < len(out) && (out[pos] == 0 || out[pos] == '\n') {
			pos++
		}
		// The diff of the commit is separated from its metadata by a blank
		// line, so the entries start behind one more newline. A merge has no
		// diff and no separator: the newline stays and its absence is fine
		// either way, the next token failing the status shape ends an empty
		// entry list the same.
		if pos < len(out) && out[pos] == '\n' {
			pos++
		}
		var paths [][3]string
		for pos < len(out) {
			token, next, ok := nameStatusToken(out, pos)
			if !ok {
				pos = next
				break
			}
			if !isNameStatusToken(token) {
				break // the next commit's metadata starts here
			}
			pos = next
			var p [3]string
			p[0] = token
			need := 1
			if token[0] == 'R' || token[0] == 'C' {
				need = 2
			}
			complete := true
			for k := 0; k < need; k++ {
				end := bytes.IndexByte(out[pos:], 0)
				if end < 0 {
					complete = false
					pos = len(out)
					break
				}
				p[1+k] = string(out[pos : pos+end])
				pos += end + 1
			}
			if complete {
				paths = append(paths, p)
			}
		}
		parsed := ParseLog([]byte(meta))
		if len(parsed) == 0 {
			continue
		}
		e := fileHistoryEntry{commit: FileHistoryCommit{Commit: parsed[0], Path: current}}
		if len(paths) > 0 {
			e.status = paths[0][0][0]
			if e.status == 'R' {
				e.origNew = [2]string{paths[0][1], paths[0][2]}
			}
		}
		entries = append(entries, e)
	}
	return entries
}

// parseNameStatusEntries parses the output of git diff-tree --name-status -z:
// status entries exactly as parseFileHistorySegment reads them, but with no
// commit metadata in between.
func parseNameStatusEntries(out []byte) [][3]string {
	var entries [][3]string
	pos := 0
	for pos < len(out) {
		token, next, ok := nameStatusToken(out, pos)
		if !ok {
			break
		}
		if !isNameStatusToken(token) {
			break
		}
		pos = next
		var p [3]string
		p[0] = token
		need := 1
		if token[0] == 'R' || token[0] == 'C' {
			need = 2
		}
		complete := true
		for k := 0; k < need; k++ {
			end := bytes.IndexByte(out[pos:], 0)
			if end < 0 {
				complete = false
				pos = len(out)
				break
			}
			p[1+k] = string(out[pos : pos+end])
			pos += end + 1
		}
		if complete {
			entries = append(entries, p)
		}
	}
	return entries
}

// nameStatusToken reads the NUL-terminated token at pos. ok is false when
// no NUL remains; next is where the token's successor would start.
func nameStatusToken(out []byte, pos int) (token string, next int, ok bool) {
	end := bytes.IndexByte(out[pos:], 0)
	if end < 0 {
		return "", len(out), false
	}
	return string(out[pos : pos+end]), pos + end + 1, true
}

// isNameStatusToken reports whether token leads a name-status entry: a
// status letter, with the similarity score of a rename or copy behind it.
// The commit metadata that follows the entries is a full hash and never has
// this shape, so the entries of one commit end exactly at the next token
// failing it.
func isNameStatusToken(token string) bool {
	if len(token) == 0 || len(token) > 4 {
		return false
	}
	switch token[0] {
	case 'A', 'C', 'D', 'M', 'R', 'T', 'U', 'X', 'B':
	default:
		return false
	}
	if len(token) == 1 {
		return token[0] != 'R' && token[0] != 'C'
	}
	if token[0] != 'R' && token[0] != 'C' {
		return false
	}
	for i := 1; i < len(token); i++ {
		if token[i] < '0' || token[i] > '9' {
			return false
		}
	}
	return true
}

// fileHistoryCommits strips the per-commit paths of FileHistoryLog down to
// the commits themselves.
func fileHistoryCommits(entries []FileHistoryCommit) []Commit {
	if entries == nil {
		return nil
	}
	commits := make([]Commit, len(entries))
	for i, e := range entries {
		commits[i] = e.Commit
	}
	return commits
}
