// Package diaglog appends diagnostic event lines to diagnostics.log in the
// app's logs directory, rotating the file at a fixed size. Logging is off
// until a directory is set, and every failure drops the line silently.
package diaglog

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// maxSize is the size diagnostics.log may reach before the next line
// rotates it aside: the file is renamed to diagnostics.log.1 — replacing the
// previous one — and the line starts a fresh file. One rotation generation
// is enough for a diagnostic log that answers what happened in one run.
const maxSize = 1 << 20

// mu serializes every diagnostics write and the directory setting.
// A write is rare — one line per event — so the lock never contends with the
// UI, and lines of concurrent goroutines can never interleave.
var mu sync.Mutex

// logDir is the directory diagnostics.log appends in. Empty means
// logging is off: nothing is written anywhere, which is the state every
// test that does not set it runs in — the log must never land in the user's
// real logs directory from a test or a caller that did not opt in.
var logDir string

// SetDir points the diagnostics log at dir, or turns logging off with
// the empty string. The app sets it once the data directory is configured; tests
// set a temporary directory and reset it in their cleanup.
func SetDir(dir string) {
	mu.Lock()
	logDir = dir
	mu.Unlock()
}

// quoteValue formats one value for the log line: values are bare unless
// they contain whitespace or a quote, which strconv.Quote then escapes so a
// line never breaks. Only fixed strings ever reach the log — event names,
// reasons, numbers, page names — never paths, host or user names, branch
// names, commit hashes or subjects.
func quoteValue(v string) string {
	if strings.ContainsAny(v, " \t\n\r\"") {
		return strconv.Quote(v)
	}
	return v
}

// Log appends one event line to diagnostics.log in the configured
// directory: the UTC time with millisecond precision, the event, then the
// key=value pairs in order. Logging does nothing when no directory was set.
// Every failure — a missing or unwritable directory, a failed rename — drops
// the line silently: diagnostics must never surface as an error, a dialog or
// a stalled UI.
func Log(event string, kv ...string) {
	mu.Lock()
	defer mu.Unlock()
	if logDir == "" {
		return
	}

	var line strings.Builder
	line.WriteString(time.Now().UTC().Format("2006-01-02T15:04:05.000Z"))
	line.WriteByte(' ')
	line.WriteString(event)
	for i := 0; i+1 < len(kv); i += 2 {
		line.WriteByte(' ')
		line.WriteString(kv[i])
		line.WriteByte('=')
		line.WriteString(quoteValue(kv[i+1]))
	}
	line.WriteByte('\n')

	path := filepath.Join(logDir, "diagnostics.log")
	if info, err := os.Stat(path); err == nil && info.Size() >= maxSize {
		rotated := path + ".1"
		if err := os.Remove(rotated); err != nil && !os.IsNotExist(err) {
			return
		}
		if err := os.Rename(path, rotated); err != nil {
			return
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line.String())
	_ = f.Close()
}
