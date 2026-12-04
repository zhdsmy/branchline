package git

import (
	"bytes"
	"context"
	"fmt"
	"sort"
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

// SummarizeStats folds one read's data into the summary of one period, in
// the timezone loc. The period counts the commits whose author time is not
// before its boundary — exactly twelve calendar months or exactly 30×24
// hours before now — and a commit authored ahead of now counts in every
// period. The author table sorts by commits descending, ties by name and
// then email ascending, keeps the first hundred rows and folds the rest
// into MoreLine. The buckets cover the whole period without gaps — years
// for All Time, calendar months for Last 12 Months, days for Last 30
// Days — empty ones at zero, and a commit ahead of now counts in the last
// one.
func SummarizeStats(data StatsData, period StatsPeriod, now time.Time, loc *time.Location) StatsSummary {
	if loc == nil {
		loc = time.Local
	}

	counts := map[int]int{}
	var earliest, latest int64
	total := 0
	first := true
	for _, c := range data.Commits {
		if !statsInPeriod(c.Time, period, now) {
			continue
		}
		total++
		counts[c.Author]++
		if first || c.Time < earliest {
			earliest = c.Time
		}
		if first || c.Time > latest {
			latest = c.Time
		}
		first = false
	}

	sum := StatsSummary{TotalCommits: total, TotalAuthors: len(counts)}
	if total == 0 {
		return sum
	}
	sum.Earliest = time.Unix(earliest, 0).In(loc).Format("2006-01-02")
	sum.Latest = time.Unix(latest, 0).In(loc).Format("2006-01-02")

	rows := make([]StatsAuthorRow, 0, len(counts))
	for idx, count := range counts {
		a := data.Authors[idx]
		rows = append(rows, StatsAuthorRow{
			Name:    a.Name,
			Email:   a.Email,
			Commits: count,
			Share:   fmt.Sprintf("%.1f%%", float64(count)*100/float64(total)),
		})
	}
	sort.Slice(rows, func(i, j int) bool { return statsAuthorLess(rows[i], rows[j]) })
	if len(rows) > 100 {
		rest := rows[100:]
		rows = rows[:100]
		moreCommits := 0
		for _, row := range rest {
			moreCommits += row.Commits
		}
		sum.MoreLine = fmt.Sprintf("and %d more %s with %d %s",
			len(rest), statsPlural(len(rest), "author", "authors"),
			moreCommits, statsPlural(moreCommits, "commit", "commits"))
	}
	sum.Rows = rows
	sum.Buckets = statsBuckets(data, period, now, loc, earliest, latest)
	return sum
}

// statsPlural picks the singular or plural spelling of a count's noun.
func statsPlural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// statsAuthorLess orders the author table: by commits descending, ties by
// name and then email ascending.
func statsAuthorLess(a, b StatsAuthorRow) bool {
	if a.Commits != b.Commits {
		return a.Commits > b.Commits
	}
	if a.Name != b.Name {
		return a.Name < b.Name
	}
	return a.Email < b.Email
}

// statsBuckets distributes the period's commits over its cells. The cells
// are years from the earliest commit's year to the later of this year and
// the latest commit's year for All Time, the twelve calendar months ending
// this month for Last 12 Months, and the thirty days ending today for Last
// 30 Days. A commit ahead of now counts in the last cell; one inside the
// period but before the first cell's own span — the boundary sits inside
// the first month or day — counts in the first one. Everything keys on the
// civil calendar of loc, so a daylight-saving jump never shifts a commit
// into the wrong cell.
func statsBuckets(data StatsData, period StatsPeriod, now time.Time, loc *time.Location, earliest, latest int64) []StatsBucket {
	nowLocal := now.In(loc)
	var labels []string
	keys := map[int]int{}
	switch period {
	case StatsLast12Months:
		first := time.Date(nowLocal.Year(), nowLocal.Month(), 1, 0, 0, 0, 0, loc)
		first = first.AddDate(0, -11, 0)
		for i := 0; i < 12; i++ {
			month := first.AddDate(0, i, 0)
			labels = append(labels, month.Format("2006-01"))
			keys[month.Year()*100+int(month.Month())] = i
		}
	case StatsLast30Days:
		first := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
		first = first.AddDate(0, 0, -29)
		for i := 0; i < 30; i++ {
			day := first.AddDate(0, 0, i)
			labels = append(labels, day.Format("2006-01-02"))
			keys[day.Year()*10000+int(day.Month())*100+day.Day()] = i
		}
	default:
		y0 := time.Unix(earliest, 0).In(loc).Year()
		y1 := nowLocal.Year()
		if latestYear := time.Unix(latest, 0).In(loc).Year(); latestYear > y1 {
			y1 = latestYear
		}
		for y := y0; y <= y1; y++ {
			labels = append(labels, strconv.Itoa(y))
			keys[y] = y - y0
		}
	}
	if len(labels) == 0 {
		return nil
	}

	buckets := make([]StatsBucket, len(labels))
	for i, label := range labels {
		buckets[i].Label = label
	}
	nowUnix := now.Unix()
	last := len(labels) - 1
	for _, c := range data.Commits {
		if !statsInPeriod(c.Time, period, now) {
			continue
		}
		idx := last
		if c.Time <= nowUnix {
			when := time.Unix(c.Time, 0).In(loc)
			var key int
			switch period {
			case StatsLast12Months:
				key = when.Year()*100 + int(when.Month())
			case StatsLast30Days:
				key = when.Year()*10000 + int(when.Month())*100 + when.Day()
			default:
				key = when.Year()
			}
			if cell, ok := keys[key]; ok {
				idx = cell
			} else {
				idx = 0
			}
		}
		buckets[idx].Commits++
	}
	return buckets
}

// statsInPeriod reports whether the author time falls inside the period:
// not before exactly twelve calendar months back for Last 12 Months, not
// before exactly 30×24 hours back for Last 30 Days, always for All Time.
// A commit ahead of now passes every boundary, so it counts everywhere.
func statsInPeriod(unix int64, period StatsPeriod, now time.Time) bool {
	switch period {
	case StatsLast12Months:
		return unix >= now.AddDate(0, -12, 0).Unix()
	case StatsLast30Days:
		return unix >= now.Add(-30*24*time.Hour).Unix()
	default:
		return true
	}
}
