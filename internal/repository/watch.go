package repository

import "strings"

// WatchIgnoreGitDir keeps any directory named .git out of the watch, at the
// top or inside a nested tree; a plain .gitignore file or a .github directory
// is still watched.
func WatchIgnoreGitDir(rel string, isDir bool) bool {
	return isDir && (rel == ".git" || strings.HasSuffix(rel, "/.git"))
}
