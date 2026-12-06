package git

import (
	"strconv"
	"strings"
	"time"
)

// ReflogEntry is one entry of the HEAD reflog: what moved HEAD, when, and
// the commit HEAD moved to. The Index and Selector number the entry by its
// position in the walk, exactly as git reflog does — HEAD@{0} is the newest
// entry — because the read asks git for the entries' timestamps in place of
// their numbers: under --date=unix the %gd placeholder prints the entry's
// own time, never its index.
type ReflogEntry struct {
	// Selector is how git reflog names the entry: HEAD@{n}.
	Selector string
	// Index is n of HEAD@{n}, the entry's position in the walk counting
	// from the newest as zero — across pages, so the first entry of a
	// skipped page keeps its number.
	Index int
	// Time is when the operation that wrote the entry ran: git writes the
	// entry with the committer date of the moment, which --date=unix
	// prints in place of the index.
	Time time.Time
	// Action is the reflog message whole, the operation with its subject:
	// "commit (amend): …", "reset: moving to HEAD~1", "checkout: moving
	// from side to main".
	Action string
	// Commit is the commit HEAD moved to in this entry.
	Commit Commit
}

// reflogFormat is the --format of the log a reflog read parses: the
// commit's own fields as ParseLog reads them, plus the entry's selector —
// the unix seconds of the entry under --date=unix — and its message. The
// record separator ends each entry exactly as it does the log's.
const reflogFormat = "%H%x1f%P%x1f%an%x1f%ae%x1f%at%x1f%gd%x1f%gs%x1f%s%x1e"

// Reflog reads the HEAD reflog of the repository, newest first: the
// entries a reset, amend, rebase or branch deletion stranded commits leave
// behind. skip leaves out the first entries for the next page, as git
// log --skip does, without disturbing the numbering of the entries that
// follow; limit caps the page, 100 entries when not positive. An unborn
// HEAD has no reflog, and a repository with reflogging off writes none:
// both read as no entries rather than an error.
func (r *Repo) Reflog(skip, limit int) ([]ReflogEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	if skip < 0 {
		skip = 0
	}
	args := []string{"log", "-g", "--date=unix", "--format=" + reflogFormat, "-n", strconv.Itoa(limit)}
	if skip > 0 {
		args = append(args, "--skip", strconv.Itoa(skip))
	}
	// HEAD resolves the walk to exactly the entries the recovery dialog
	// offers: HEAD's own. Without it the walk is no longer the reflog of
	// HEAD alone, and the trailing "--" keeps the resolution strict, so an
	// unborn HEAD fails the walk instead of silently listing nothing.
	args = append(args, "HEAD", "--")
	out, err := r.run(quick, args...)
	if err != nil {
		// An unborn HEAD — an empty repository or a not yet committed
		// orphan branch — fails the walk with "fatal: bad revision 'HEAD'"
		// and exit code 128, exactly as the log walk's does. The structured
		// probe confirming the unborn HEAD means the reflog is empty, not
		// the read failed; a corrupt HEAD or a connection failure is
		// returned as the error it is.
		if ExitCode(err) == 128 && r.isUnbornHEAD() {
			return nil, nil
		}
		return nil, err
	}
	return parseReflog(out, skip), nil
}

// parseReflog parses git log -g --date=unix --format=reflogFormat. The
// entry's number is its position in the walk plus the page's skip, because
// --date=unix prints the entry's timestamp into %gd in place of it.
func parseReflog(out []byte, skip int) []ReflogEntry {
	var entries []ReflogEntry
	for _, rec := range strings.Split(string(out), recordSep) {
		rec = strings.TrimLeft(rec, "\n")
		if rec == "" {
			continue
		}
		f := strings.SplitN(rec, fieldSep, 8)
		if len(f) < 8 {
			continue
		}
		n := skip + len(entries)
		entries = append(entries, ReflogEntry{
			Selector: "HEAD@{" + strconv.Itoa(n) + "}",
			Index:    n,
			Time:     reflogEntryTime(f[5]),
			Action:   f[6],
			Commit: Commit{
				Hash:        f[0],
				Parents:     strings.Fields(f[1]),
				Author:      f[2],
				AuthorEmail: f[3],
				Date:        unixTime(f[4]),
				Subject:     f[7],
			},
		})
	}
	return entries
}

// reflogEntryTime reads the unix seconds --date=unix prints into the
// selector of a reflog entry, "HEAD@{1747299000}". The braces frame the
// digits exactly; a selector arriving in any other shape reads as no time
// rather than a wrong one.
func reflogEntryTime(selector string) time.Time {
	if !strings.HasPrefix(selector, "HEAD@{") || !strings.HasSuffix(selector, "}") {
		return time.Time{}
	}
	n, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(selector, "HEAD@{"), "}"), 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(n, 0)
}
