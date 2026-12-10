package app

import (
	"github.com/zhdsmy/branchline/internal/historyview"
)

// fileBlameCache returns the blame result cache of this app instance. It is
// deliberately not part of the inspector state: closing the inspector resets
// that state wholesale, while the cache is exactly what must survive the
// close so the next open of the same file at the same commit reads no Git.
func (a *app) fileBlameCache() *historyview.BlameCache {
	return featureState(a, func() *historyview.BlameCache {
		return &historyview.BlameCache{}
	})
}
