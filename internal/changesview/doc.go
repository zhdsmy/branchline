// Package changesview derives the Local Changes view from a status
// snapshot: the sections, filter and folder tree of the file list, the keys
// of file rows, and the plans and confirmation text of the commit, unstage
// and discard actions. It keeps no UI state; the app owns the drafts and
// selections and calls in here.
package changesview
