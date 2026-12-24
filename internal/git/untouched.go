package git

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
)

// dropUntouched removes from st the unstaged files that stand exactly as git
// recorded them in the index. It is for a status read with filters switched
// off, whose raw output is out.
//
// Git trusts the times in the index to the second. A file written in the
// same second as the index can have changed since, so git compares its
// content. With the filter of the file switched off, that comparison holds
// the file as it was checked out against what the filter stored, and finds a
// change where there is none: after a switch of branches it lists every
// filtered file the switch wrote.
//
// The index and the file system also keep the fractions of the second. A
// file of the same size, times and inode as in the index is the file git
// wrote. Every write changes the time of the last change, which no program
// can set back. Where anything differs or cannot be read, the row stays.
//
// The status is of r, or of the submodule that the options in at lead to.
func (r *Repo) dropUntouched(st *Status, out []byte, at ...string) {
	paths := contentRows(out)
	untouched := map[string]bool{}
	for len(paths) > 0 {
		n, size := 0, 0
		for n < len(paths) && (n == 0 || size+len(ShellQuote(paths[n]))+1 <= pathBatchLimit) {
			size += len(ShellQuote(paths[n])) + 1
			n++
		}
		args := append(slices.Clone(at), "-c", "alias.branchlinescript=!"+untouchedScript(paths[:n]), "branchlinescript")
		answer, err := r.run(quick, args...)
		if err != nil {
			return
		}
		for _, path := range parseUntouched(string(answer), paths[:n]) {
			untouched[path] = true
		}
		paths = paths[n:]
	}
	st.Unstaged = slices.DeleteFunc(st.Unstaged, func(f FileChange) bool {
		return f.Status == 'M' && untouched[f.Path]
	})
}

// contentRows lists the files a git status --porcelain=v2 -z reports as
// modified in the working tree by their content alone: no submodules, and no
// files whose mode is another one than in the index.
func contentRows(out []byte) []string {
	var paths []string
	fields := bytes.Split(out, []byte{0})
	for i := 0; i < len(fields); i++ {
		// "1 XY sub mH mI mW hH hI path", and "2 XY sub mH mI mW hH hI score
		// path" with the old path in a field of its own.
		n := 0
		switch {
		case bytes.HasPrefix(fields[i], []byte("1 ")):
			n = 9
		case bytes.HasPrefix(fields[i], []byte("2 ")):
			n = 10
		default:
			continue
		}
		f := strings.SplitN(string(fields[i]), " ", n)
		if n == 10 {
			i++
		}
		if len(f) == n && strings.HasSuffix(f[1], "M") && f[2] == "N..." && f[4] == f[5] {
			paths = append(paths, f[n-1])
		}
	}
	return paths
}

// untouchedScript is the POSIX sh program that prints what the index holds
// about the files at paths, a NUL, and one line per file with what the file
// system holds. GNU and BusyBox stat know -c, BSD stat knows -f.
func untouchedScript(paths []string) string {
	var b strings.Builder
	b.WriteString("set --")
	for _, path := range paths {
		b.WriteString(" " + ShellQuote(path))
	}
	b.WriteString(`; git ls-files --debug -z -- "$@" || exit 1; printf '\000'; `)
	b.WriteString(`if stat -c %s . >/dev/null 2>&1; then stat -c '%s %Y %y %Z %z %i' -- "$@"; else stat -f '%z %Fm %Fc %i' -- "$@"; fi; exit 0`)
	return b.String()
}

// fileStamp is what tells a file from the same file after a write. The size
// and the inode are the low 32 bits, which is what the index has room for.
type fileStamp struct {
	size, inode uint32
	// modified and changed are the seconds and the nanoseconds of the
	// file's two times, joined by a dot.
	modified, changed string
}

// parseUntouched reads the answer of untouchedScript for paths and returns
// the files whose two stamps are the same.
func parseUntouched(out string, paths []string) []string {
	// The answer is "path NUL entry" for each file in the index, with the
	// next path right behind the entry, then a NUL and the lines of stat.
	records := strings.Split(out, "\x00")
	lines := strings.Split(strings.TrimSuffix(records[len(records)-1], "\n"), "\n")
	if len(records) < 2 || len(lines) != len(paths) {
		return nil
	}
	index := map[string]fileStamp{}
	path := records[0]
	for _, record := range records[1 : len(records)-1] {
		entry, next, ok := cutLines(record, 5)
		if !ok {
			return nil
		}
		if stamp, ok := parseIndexStamp(entry); ok {
			index[path] = stamp
		}
		path = next
	}
	var same []string
	for i, path := range paths {
		recorded, ok := index[path]
		if !ok {
			continue
		}
		if now, ok := parseStatStamp(lines[i]); ok && now == recorded {
			same = append(same, path)
		}
	}
	return same
}

// cutLines cuts s behind its first n lines.
func cutLines(s string, n int) (lines []string, rest string, ok bool) {
	rest = s
	for range n {
		var line string
		line, rest, ok = strings.Cut(rest, "\n")
		if !ok {
			return nil, "", false
		}
		lines = append(lines, line)
	}
	return lines, rest, true
}

// parseIndexStamp reads the five lines git ls-files --debug prints for one
// file:
//
//	ctime: 1766600000:123456789
//	mtime: 1766600000:123456789
//	dev: 1	ino: 77
//	uid: 501	gid: 20
//	size: 14	flags: 0
func parseIndexStamp(lines []string) (fileStamp, bool) {
	values := map[string]string{}
	for _, line := range lines {
		for _, pair := range strings.Split(line, "\t") {
			if name, value, ok := strings.Cut(strings.TrimSpace(pair), ": "); ok {
				values[name] = value
			}
		}
	}
	seconds, fraction, _ := strings.Cut(values["mtime"], ":")
	changedSeconds, changedFraction, _ := strings.Cut(values["ctime"], ":")
	return newFileStamp(values["size"], values["ino"],
		seconds, leadingZeros(fraction), changedSeconds, leadingZeros(changedFraction))
}

// leadingZeros gives a count of nanoseconds the nine digits it has as a
// fraction of a second.
func leadingZeros(nanoseconds string) string {
	return strings.Repeat("0", max(0, 9-len(nanoseconds))) + nanoseconds
}

// parseStatStamp reads one line of the script's stat, in either form:
//
//	14 1766600000 2025-12-24 18:13:20.123456789 +0000 1766600000 2025-12-24 18:13:20.123456789 +0000 77
//	14 1766600000.123456789 1766600000.123456789 77
func parseStatStamp(line string) (fileStamp, bool) {
	f := strings.Fields(line)
	switch len(f) {
	case 10:
		_, fraction, _ := strings.Cut(f[3], ".")
		_, changedFraction, _ := strings.Cut(f[7], ".")
		return newFileStamp(f[0], f[9], f[1], fraction, f[5], changedFraction)
	case 4:
		seconds, fraction, _ := strings.Cut(f[1], ".")
		changedSeconds, changedFraction, _ := strings.Cut(f[2], ".")
		return newFileStamp(f[0], f[3], seconds, fraction, changedSeconds, changedFraction)
	}
	return fileStamp{}, false
}

// newFileStamp answers false for values that prove nothing: numbers it
// cannot read, and times without a fraction, which is what a file system or
// an index that only keeps seconds gives.
func newFileStamp(size, inode, seconds, fraction, changedSeconds, changedFraction string) (fileStamp, bool) {
	s, sizeErr := strconv.ParseUint(size, 10, 64)
	i, inodeErr := strconv.ParseUint(inode, 10, 64)
	if sizeErr != nil || inodeErr != nil {
		return fileStamp{}, false
	}
	for _, part := range []string{fraction, changedFraction} {
		if len(part) != 9 || strings.Trim(part, "0") == "" {
			return fileStamp{}, false
		}
	}
	return fileStamp{
		size:     uint32(s),
		inode:    uint32(i),
		modified: seconds + "." + fraction,
		changed:  changedSeconds + "." + changedFraction,
	}, true
}
