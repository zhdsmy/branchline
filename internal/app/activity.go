package app

import (
	"errors"
	"strconv"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
)

// activityMaxEntries bounds the records the application keeps: the newest
// ones win, and records are memory only — nothing is written to the data
// directory, so quitting the app forgets them.
const activityMaxEntries = 100

// Activity entry statuses, as the list rows and the details pane read them.
const (
	activityRunning   = "Running"
	activitySucceeded = "Succeeded"
	activityFailed    = "Failed"
)

// activityEntry is one write operation the app ran: what it was, where, when,
// how it ended, and the Git commands it ran. The log is shared with the
// operation's workers, so a running entry already shows the commands that
// finished; the entry's own fields are written on the UI thread alone.
type activityEntry struct {
	repo  string
	label string
	start time.Time
	end   time.Time
	err   string
	done  bool
	seq   int
	log   *git.CommandLog
}

// status reads the entry's state as the interface speaks it.
func (e *activityEntry) status() string {
	switch {
	case !e.done:
		return activityRunning
	case e.err != "":
		return activityFailed
	}
	return activitySucceeded
}

// duration is how long the operation ran, or has been running. Entries the
// clock reports zero elapsed time for read as zero, matching the display of
// an operation too fast to measure.
func (e *activityEntry) duration(now time.Time) time.Duration {
	end := e.end
	if !e.done {
		end = now
	}
	return max(end.Sub(e.start), 0)
}

// commands is the operations the entry recorded so far, with the count of
// commands the log's bounds dropped. A running entry reads the shared log
// live; the snapshot is a deep copy, so the interface never races the worker
// still appending.
func (e *activityEntry) commands() ([]git.CommandRecord, int) {
	if e.log == nil {
		return nil, 0
	}
	return e.log.Snapshot()
}

// finish closes the entry with the operation's outcome. The error text is
// redacted and bounded here, so whatever the window shows can never carry a
// credential a Git output echoed.
func (e *activityEntry) finish(err error, now time.Time) {
	e.done = true
	e.end = now
	if err != nil {
		e.err = git.BoundActivityError(err.Error())
	}
}

// activityLog is the application's record of write operations, newest last.
// Every method runs on the UI thread; the command logs inside the entries
// carry their own synchronization for the workers appending to them.
//
// onChange, when set, runs after entries begin, finish or clear. The window
// hook uses it to repaint an open Activity window, because the frame that
// completes a write redraws only the main window.
type activityLog struct {
	entries  []*activityEntry
	seq      int
	now      func() time.Time
	onChange func()
}

func newActivityLog() *activityLog {
	return &activityLog{now: time.Now}
}

func (l *activityLog) clock() time.Time {
	if l.now == nil {
		return time.Now()
	}
	return l.now()
}

// begin opens the record of one write operation and returns it with the log
// its commands must record into. Only the newest activityMaxEntries entries
// survive: older ones drop off the end of the list, running or not.
func (l *activityLog) begin(repo, label string) *activityEntry {
	l.seq++
	e := &activityEntry{
		repo:  git.BoundActivityLabel(repo),
		label: git.BoundActivityLabel(label),
		start: l.clock(),
		seq:   l.seq,
		log:   git.NewCommandLog(),
	}
	l.entries = append(l.entries, e)
	if len(l.entries) > activityMaxEntries {
		kept := make([]*activityEntry, activityMaxEntries)
		copy(kept, l.entries[len(l.entries)-activityMaxEntries:])
		l.entries = kept
	}
	l.changed()
	return e
}

// changed notifies the open window that the records moved.
func (l *activityLog) changed() {
	if l.onChange != nil {
		l.onChange()
	}
}

// finishEntry closes an entry exactly once. It is nil-safe so completion
// paths shared with operations that never began an entry stay simple.
func (l *activityLog) finishEntry(e *activityEntry, err error) {
	if e == nil || e.done {
		return
	}
	// A syncNoteError is not a failure: it exists only for operations that
	// completed without an error, carrying the "nothing to do" note the
	// toolbar shows as a toast. The record of such an operation reads as the
	// success it is.
	var note *syncNoteError
	if errors.As(err, &note) {
		err = nil
	}
	e.finish(err, l.clock())
	l.changed()
}

// clearFinished drops every completed entry, keeping the running ones. It
// reports whether the call had anything to remove, which is what enables the
// button.
func (l *activityLog) clearFinished() {
	kept := make([]*activityEntry, 0, len(l.entries))
	for _, e := range l.entries {
		if !e.done {
			kept = append(kept, e)
		}
	}
	l.entries = kept
	l.changed()
}

// hasFinished reports whether any entry has completed, the enable condition
// of Clear Finished.
func (l *activityLog) hasFinished() bool {
	for _, e := range l.entries {
		if e.done {
			return true
		}
	}
	return false
}

// formatActivityDuration writes a duration for the list rows and the details
// pane: compact and stable, never the multi-unit form time.Duration grows
// into for long operations.
func formatActivityDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Second:
		return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
	case d < time.Minute:
		return formatActivityTenths(d) + "s"
	default:
		m := int(d / time.Minute)
		sec := int((d % time.Minute) / time.Second)
		if sec == 0 {
			return strconv.Itoa(m) + "m"
		}
		return strconv.Itoa(m) + "m " + strconv.Itoa(sec) + "s"
	}
}

// formatActivityTenths renders sub-minute durations with one decimal of a
// second, trimming a trailing zero so exact seconds read "4s" rather than
// "4.0s".
func formatActivityTenths(d time.Duration) string {
	tenths := int64(d) / (int64(time.Second) / 10)
	whole := tenths / 10
	frac := tenths % 10
	if frac == 0 {
		return strconv.FormatInt(whole, 10)
	}
	return strconv.FormatInt(whole, 10) + "." + strconv.FormatInt(frac, 10)
}
