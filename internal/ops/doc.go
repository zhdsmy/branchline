// Package ops holds the guarded repository write operations: each re-reads
// the repository state the user acted on and refuses to run when it moved,
// then runs the Git commands of the operation.
package ops
