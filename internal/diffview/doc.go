// Package diffview derives what the diff panel loads and shows from plain
// values: the request for one file diff with its identity, title and badge,
// the header compactness level, the context line tiers and their tooltips,
// the blob sides of an image diff, and the markers of binary patches. It
// keeps no UI state; the app owns the panel, its loads and rendering.
package diffview
