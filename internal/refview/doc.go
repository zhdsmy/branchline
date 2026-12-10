// Package refview derives the reference lists of the sidebar from a
// repository snapshot: the sort orders and their cache, the folder grouping
// of slashed names, the ahead and behind text of tracking branches, the keys
// and counts of the multi-selection, and the rows the batch dialogs capture
// and re-verify before a push or delete. It keeps no UI state; the app owns
// the selection, the open dialogs and rendering.
package refview
