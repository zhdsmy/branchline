package git

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// StatsScope chooses which commits the statistics read walks: HEAD alone —
// the current branch — or every branch, remote branch and tag.
type StatsScope int

const (
	// StatsCurrentBranch walks the commits HEAD reaches.
	StatsCurrentBranch StatsScope = iota
	// StatsAllBranches walks every branch, remote branch and tag.
	StatsAllBranches
)

// StatsAuthor is one author of the statistics read: the mailmapped name
// and email exactly as git shortlog groups them.
type StatsAuthor struct {
	Name  string
	Email string
}

// StatsCommit is one commit of the statistics read: the author time in
// Unix seconds and the index of its author in the data's table, so an
// author the walk meets a thousand times is stored once.
type StatsCommit struct {
	Time   int64
	Author int
}

// StatsData is what one statistics read produced: the authors the walk
// met, each stored once, and one entry per commit.
type StatsData struct {
	Authors []StatsAuthor
	Commits []StatsCommit
}

// StatsCommits reads the non-merge commits of scope in one streaming
// git log — git log --no-merges --format=%at%x00%aN%x00%aE over HEAD or
// over every branch, remote branch and tag — never holding the command's
// output in memory: each line parses as it arrives into the author time
// and the author's index in a table that stores every author once. The
// author placeholders are the mailmapped ones, so the grouping matches
// git shortlog -sne over the same revisions. progress is called with the
// count read so far once per 2000 commits, on the goroutine that called
// StatsCommits.
//
// An unborn HEAD reads as no commits rather than failing: the probe
// rev-parse --verify --quiet HEAD decides it ahead of the walk, so the
// answer never depends on matching git's error text. A cancellation of
// the Repo's WithContext copy stops git: parsing drops whatever still
// arrives and the error reports the cancellation, as errors.Is(err,
// context.Canceled) shows, exactly as BlameIncremental's does.
func (r *Repo) StatsCommits(scope StatsScope, progress func(read int)) (StatsData, error) {
	revs := []string{"--branches", "--remotes", "--tags"}
	if scope == StatsCurrentBranch {
		// HEAD is the walk's only revision, and an unborn one fails it.
		// The probe answers that case structured: no commits yet is an
		// empty result, never an error.
		if _, err := r.run(quick, "rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
			if ctxErr := r.baseCtx().Err(); ctxErr != nil {
				return StatsData{}, ctxErr
			}
			return StatsData{}, nil
		}
		revs = []string{"HEAD"}
	}
	args := []string{"log", "--no-merges", "--format=%at%x00%aN%x00%aE"}
	args = append(args, revs...)
	args = append(args, "--")

	base := r.baseCtx()
	p := &statsParser{index: map[StatsAuthor]int{}, progress: progress, ctx: base}
	err := r.runStreaming(base, slow, nil, p, args...)
	if err != nil {
		return StatsData{}, err
	}
	if base.Err() != nil {
		return StatsData{}, base.Err()
	}
	if err := p.finish(); err != nil {
		return StatsData{}, err
	}
	return StatsData{Authors: p.authors, Commits: p.commits}, nil
}

// statsParser parses the lines of the statistics walk as they stream in:
// author time, mailmapped name and mailmapped email, NUL-separated. A
// write can end anywhere, so the partial line waits for the rest of its
// bytes. Parsing stops the moment the read's context ends: the bytes of a
// command being killed are nobody's answer.
type statsParser struct {
	authors  []StatsAuthor
	index    map[StatsAuthor]int
	commits  []StatsCommit
	line     []byte
	progress func(read int)
	ctx      context.Context
	corrupt  error
}

// Write consumes the next piece of the stream, parsing every complete
// line it carries. It never fails: a malformed line is remembered for the
// answer instead of cutting the stream short, since git writes the whole
// walk either way.
func (p *statsParser) Write(b []byte) (int, error) {
	total := len(b)
	if p.ctx.Err() != nil {
		return total, nil
	}
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			p.line = append(p.line, b...)
			return total, nil
		}
		p.line = append(p.line, b[:i]...)
		p.parseLine(string(p.line))
		p.line = p.line[:0]
		b = b[i+1:]
	}
	return total, nil
}

// parseLine records one commit of the walk. The line is corrupt when the
// time does not parse or the two NUL separators are missing — the stream's
// own framing, never a valid commit: git strips newlines from names when
// the commit is written, so one entry is always exactly one line.
func (p *statsParser) parseLine(line string) {
	if p.corrupt != nil {
		return
	}
	when, rest, ok := strings.Cut(line, "\x00")
	if !ok {
		p.corrupt = fmt.Errorf("git log: malformed statistics line %q", statsTrunc(line))
		return
	}
	name, email, ok := strings.Cut(rest, "\x00")
	if !ok {
		p.corrupt = fmt.Errorf("git log: malformed statistics line %q", statsTrunc(line))
		return
	}
	unix, err := strconv.ParseInt(when, 10, 64)
	if err != nil {
		p.corrupt = fmt.Errorf("git log: malformed author time %q", statsTrunc(when))
		return
	}
	author := StatsAuthor{Name: name, Email: email}
	idx, known := p.index[author]
	if !known {
		idx = len(p.authors)
		p.authors = append(p.authors, author)
		p.index[author] = idx
	}
	p.commits = append(p.commits, StatsCommit{Time: unix, Author: idx})
	if p.progress != nil && len(p.commits)%2000 == 0 {
		p.progress(len(p.commits))
	}
}

// statsTrunc shortens a malformed piece of the stream for the error text.
func statsTrunc(s string) string {
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}

// finish answers the stream's parse error, or the error of a trailing
// partial line: a complete walk ends every entry with its newline, so
// leftover bytes mean the stream broke.
func (p *statsParser) finish() error {
	if p.corrupt != nil {
		return p.corrupt
	}
	if len(p.line) > 0 {
		return fmt.Errorf("git log: truncated statistics line %q", statsTrunc(string(p.line)))
	}
	return nil
}

// StatsPeriod chooses which commits the summary counts.
type StatsPeriod int

const (
	// StatsAllTime counts every commit the read produced.
	StatsAllTime StatsPeriod = iota
	// StatsLast12Months counts the commits since exactly twelve calendar
	// months before now.
	StatsLast12Months
	// StatsLast30Days counts the commits since exactly 30×24 hours before
	// now.
	StatsLast30Days
)

// StatsAuthorRow is one row of the summary's author table: the mailmapped
// identity, its commit count of the period, and the percentage of the
// period's commits, one decimal.
type StatsAuthorRow struct {
	Name    string
	Email   string
	Commits int
	Share   string
}

// StatsBucket is one activity cell of the summary: the year, month or day
// the label names and the commits falling in it, empty buckets included.
type StatsBucket struct {
	Label   string
	Commits int
}

// StatsSummary is what the statistics dialog shows for one period: the
// totals, the earliest and latest author dates, the author table with its
// fold line, and the activity buckets.
type StatsSummary struct {
	TotalCommits int
	TotalAuthors int
	Earliest     string
	Latest       string
	Rows         []StatsAuthorRow
	MoreLine     string
	Buckets      []StatsBucket
}

// SummarizeStats folds one read's data into the summary of one period.
func SummarizeStats(data StatsData, period StatsPeriod, now time.Time, loc *time.Location) StatsSummary {
	return StatsSummary{}
}
