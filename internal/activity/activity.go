// Package activity records the write operations the app runs: what ran,
// where, how it ended, and the Git commands it ran.
package activity

import (
	"errors"
	"strconv"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
)

// MaxEntries bounds the records the application keeps: the newest
// ones win, and records are memory only — nothing is written to the data
// directory, so quitting the app forgets them.
const MaxEntries = 100

// Activity entry statuses, as the list rows and the details pane read them.
const (
	Running   = "Running"
	Succeeded = "Succeeded"
	Failed    = "Failed"
)

// Entry is one write operation the app ran: what it was, where, when,
// how it ended, and the Git commands it ran. The log is shared with the
// operation's workers, so a running entry already shows the commands that
// finished; the entry's own fields are written on the UI thread alone.
type Entry struct {
	Repo       string
	Label      string
	Start      time.Time
	end        time.Time
	Err        string
	Done       bool
	Seq        int
	CommandLog *git.CommandLog
}

// Status reads the entry's state as the interface speaks it.
func (e *Entry) Status() string {
	switch {
	case !e.Done:
		return Running
	case e.Err != "":
		return Failed
	}
	return Succeeded
}

// Duration is how long the operation ran, or has been running. Entries the
// clock reports zero elapsed time for read as zero, matching the display of
// an operation too fast to measure.
func (e *Entry) Duration(now time.Time) time.Duration {
	end := e.end
	if !e.Done {
		end = now
	}
	return max(end.Sub(e.Start), 0)
}

// Commands is the operations the entry recorded so far, with the count of
// commands the log's bounds dropped. A running entry reads the shared log
// live; the snapshot is a deep copy, so the interface never races the worker
// still appending.
func (e *Entry) Commands() ([]git.CommandRecord, int) {
	if e.CommandLog == nil {
		return nil, 0
	}
	return e.CommandLog.Snapshot()
}

// finish closes the entry with the operation's outcome. The error text is
// redacted and bounded here, so whatever the window shows can never carry a
// credential a Git output echoed.
func (e *Entry) finish(err error, now time.Time) {
	e.Done = true
	e.end = now
	if err != nil {
		e.Err = git.BoundActivityError(err.Error())
	}
}

// Log is the application's record of write operations, newest last.
// Every method runs on the UI thread; the command logs inside the entries
// carry their own synchronization for the workers appending to them.
//
// OnChange, when set, runs after entries begin, finish or clear. The window
// hook uses it to repaint an open Activity window, because the frame that
// completes a write redraws only the main window.
type Log struct {
	Entries  []*Entry
	seq      int
	Now      func() time.Time
	OnChange func()
}

// New returns an empty log that reads the wall clock.
func New() *Log {
	return &Log{Now: time.Now}
}

// Clock is the log's time source: Now when set, the wall clock otherwise.
func (l *Log) Clock() time.Time {
	if l.Now == nil {
		return time.Now()
	}
	return l.Now()
}

// Begin opens the record of one write operation and returns it with the log
// its commands must record into. Only the newest MaxEntries entries
// survive: older ones drop off the end of the list, running or not.
func (l *Log) Begin(repo, label string) *Entry {
	l.seq++
	e := &Entry{
		Repo:       git.BoundActivityLabel(repo),
		Label:      git.BoundActivityLabel(label),
		Start:      l.Clock(),
		Seq:        l.seq,
		CommandLog: git.NewCommandLog(),
	}
	l.Entries = append(l.Entries, e)
	if len(l.Entries) > MaxEntries {
		kept := make([]*Entry, MaxEntries)
		copy(kept, l.Entries[len(l.Entries)-MaxEntries:])
		l.Entries = kept
	}
	l.changed()
	return e
}

// changed notifies the open window that the records moved.
func (l *Log) changed() {
	if l.OnChange != nil {
		l.OnChange()
	}
}

// Finish closes an entry exactly once. It is nil-safe so completion
// paths shared with operations that never began an entry stay simple.
func (l *Log) Finish(e *Entry, err error) {
	if e == nil || e.Done {
		return
	}
	// A NoteError is not a failure: it exists only for operations that
	// completed without an error, carrying the "nothing to do" note the
	// toolbar shows as a toast. The record of such an operation reads as the
	// success it is.
	var note *NoteError
	if errors.As(err, &note) {
		err = nil
	}
	e.finish(err, l.Clock())
	l.changed()
}

// ClearFinished drops every completed entry, keeping the running ones.
func (l *Log) ClearFinished() {
	kept := make([]*Entry, 0, len(l.Entries))
	for _, e := range l.Entries {
		if !e.Done {
			kept = append(kept, e)
		}
	}
	l.Entries = kept
	l.changed()
}

// HasFinished reports whether any entry has completed, the enable condition
// of Clear Finished.
func (l *Log) HasFinished() bool {
	for _, e := range l.Entries {
		if e.Done {
			return true
		}
	}
	return false
}

// FormatDuration writes a duration for the list rows and the details
// pane: compact and stable, never the multi-unit form time.Duration grows
// into for long operations.
func FormatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Second:
		return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
	case d < time.Minute:
		return formatTenths(d) + "s"
	default:
		m := int(d / time.Minute)
		sec := int((d % time.Minute) / time.Second)
		if sec == 0 {
			return strconv.Itoa(m) + "m"
		}
		return strconv.Itoa(m) + "m " + strconv.Itoa(sec) + "s"
	}
}

// formatTenths renders sub-minute durations with one decimal of a
// second, trimming a trailing zero so exact seconds read "4s" rather than
// "4.0s".
func formatTenths(d time.Duration) string {
	tenths := int64(d) / (int64(time.Second) / 10)
	whole := tenths / 10
	frac := tenths % 10
	if frac == 0 {
		return strconv.FormatInt(whole, 10)
	}
	return strconv.FormatInt(whole, 10) + "." + strconv.FormatInt(frac, 10)
}

// NoteError is an operation that finished without an error but had nothing
// to transfer: pull found nothing to fetch or push had nothing to send. The
// note is shown as a toast instead of an error.
type NoteError struct{ note string }

func (e *NoteError) Error() string { return e.note }

// Note returns the note err carries, or "" when err carries none.
func Note(err error) string {
	var n *NoteError
	if errors.As(err, &n) {
		return n.note
	}
	return ""
}

// Noted turns a successful operation with a note into a NoteError; an
// error or an empty note passes through unchanged.
func Noted(note string, err error) error {
	if err == nil && note != "" {
		return &NoteError{note: note}
	}
	return err
}
