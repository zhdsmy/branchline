package repository

import "testing"

// The production watch's ignore rule covers .git at the top and inside
// nested trees, but not .gitignore files or .github directories.
func TestWatchIgnoresOnlyGitDirs(t *testing.T) {
	for _, tc := range []struct {
		path  string
		isDir bool
		want  bool
	}{
		{".git", true, true},
		{"sub/.git", true, true},
		{"sub/deep/.git", true, true},
		{".git", false, false},
		{".gitignore", false, false},
		{".gitignore", true, false},
		{".github", true, false},
		{".github/workflows", true, false},
		{"src", true, false},
		{"src/.gitmodules", false, false},
	} {
		if got := WatchIgnoreGitDir(tc.path, tc.isDir); got != tc.want {
			t.Errorf("WatchIgnoreGitDir(%q, %v) = %v, want %v", tc.path, tc.isDir, got, tc.want)
		}
	}
}
