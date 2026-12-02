//go:build !darwin

package app

// screenshotSystemSymbolExists away from darwin: the platform has no SF
// Symbols catalog, so names are recorded but never checked. The fallback
// drawing itself is platform-independent and needs no stub.
func screenshotSystemSymbolExists(name string) (checkable, exists bool) {
	return false, false
}
