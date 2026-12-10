// Package historyview derives the History page from a repository snapshot:
// the display rows with their stash rows and collapsed merges, the graph
// width, the ref badge fold, the commit detail and changed-file tree caches,
// the all-files index, and whether a multi-commit rebase or replay can run.
// It keeps no UI state; the app owns the selections, drafts and rendering.
package historyview
