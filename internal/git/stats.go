package git

import (
	"errors"
	"time"
)

// errStatsUnimplemented is the stub failure of the statistics read, gone
// with the implementation.
var errStatsUnimplemented = errors.New("git: statistics read not implemented")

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
// git log, calling progress with the count read so far once per 2000
// commits. An unborn HEAD reads as no commits rather than failing, and
// canceling the context of the Repo's WithContext copy stops git: the
// error reports the cancellation, as errors.Is(err, context.Canceled)
// shows.
func (r *Repo) StatsCommits(scope StatsScope, progress func(read int)) (StatsData, error) {
	return StatsData{}, errStatsUnimplemented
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
// the label names and the commits falling in it, zero included.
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
