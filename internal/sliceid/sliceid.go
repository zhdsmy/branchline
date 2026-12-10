// Package sliceid tells whether two slices are the same snapshot slice, the
// identity the view caches key on.
package sliceid

// Same reports whether x and y share one backing array and length — the
// identity of the immutable snapshot slice, not just equal contents. Two
// empty slices count as the same: both sort to nothing. Retaining the source
// in the cache keeps its backing array alive, so a new snapshot can never
// reuse the address of the cached one.
func Same[T any](x, y []T) bool {
	return len(x) == len(y) && (len(x) == 0 || &x[0] == &y[0])
}
