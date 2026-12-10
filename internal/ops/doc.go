// Package ops holds the guarded repository write operations: each re-reads
// the repository state the user acted on and refuses to run when it moved,
// then runs the Git commands of the operation. Next to them are the plans
// and checks the operation dialogs derive before anything runs — the push,
// pull and remote defaults and validation, the stash, reset, Git Flow,
// submodule and bisect captures — and the clone, patch file and askpass
// plumbing the operations run through.
package ops
