package session

import (
	"github.com/zhdsmy/branchline/internal/repository"
)

// The hooks below let tests outside the package hold states a real
// operation passes through too quickly to observe. Production code never
// calls them.

// SetBusyForTest marks the session busy under label, as a running write
// does, or idle when label is empty.
func (s *Session) SetBusyForTest(label string) {
	s.busy = label != ""
	s.busyLabel = label
}

// SetLoadedForTest sets whether the session holds a loaded snapshot.
func (s *Session) SetLoadedForTest(loaded bool) { s.loaded = loaded }

// SetSnapshotForTest replaces the loaded snapshot.
func (s *Session) SetSnapshotForTest(snap repository.Snapshot) { s.snapshot = snap }

// SetActionErrForTest sets the error the last write reported.
func (s *Session) SetActionErrForTest(err error) { s.actionErr = err }

// PendingReadsForTest counts the reads whose cancel entry is still held.
func (s *Session) PendingReadsForTest() int { return len(s.readCancels) }

// HasPendingReadForTest reports whether the read of scope still holds its
// cancel entry.
func (s *Session) HasPendingReadForTest(scope string) bool {
	return s.readCancels[scope] != nil
}

// ReadSeqForTest is the sequence number of the newest read of scope.
func (s *Session) ReadSeqForTest(scope string) uint64 { return s.readSeq[scope] }
