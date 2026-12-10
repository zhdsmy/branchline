package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/diaglog"
)

// useDiagLogDir points the diagnostics log at dir for the test and turns it
// back off in the cleanup, so no test of this package ever inherits a live
// log directory from another.
func useDiagLogDir(t *testing.T, dir string) {
	t.Helper()
	diaglog.SetDir(dir)
	t.Cleanup(func() { diaglog.SetDir("") })
}

// readDiagLog returns the contents of the diagnostics log in dir, or fails
// the test when the file is missing.
func readDiagLog(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "diagnostics.log"))
	if err != nil {
		t.Fatalf("read diagnostics.log: %v", err)
	}
	return string(data)
}

// diagLogLines returns the non-empty lines of text.
func diagLogLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}
