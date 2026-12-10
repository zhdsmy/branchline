package app

// The ahead/behind count text the sidebar shows beside a local branch's
// name, shared with the submodule rows' state pieces, and the gone-upstream
// mark of a branch whose upstream no longer exists. The strings are
// computed where the rows' data is — the sidebar's row table for branches,
// the state read for submodules — never while a row draws.

// fallbackCloudSlash is the geometric gone-upstream icon used on systems
// without SF Symbols, stroked like the other fallback icons: a cloud with a
// slash through it.
var fallbackCloudSlash = mustSVG(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M4.5 11.5a2.8 2.8 0 0 1-.5-5.55 3.6 3.6 0 0 1 7-.6 2.9 2.9 0 0 1 .5 6.15"/><path d="M12.5 3.5l-9 9"/></svg>`)
