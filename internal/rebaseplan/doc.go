// Package rebaseplan derives the interactive rebase plan from its rows:
// the action choices, moving and dragging rows, the problem that blocks the
// plan, the fold chains of squash and fixup rows with the commit messages
// they need, the backup ref preview, and the result commits the plan leaves
// behind. It keeps no UI state; the app owns the form, the message drafts
// and the loading of the original messages.
package rebaseplan
