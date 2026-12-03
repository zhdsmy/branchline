package app

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// useDiagLogDir points the diagnostics log at dir for the test and turns it
// back off in the cleanup, so no test of this package ever inherits a live
// log directory from another.
func useDiagLogDir(t *testing.T, dir string) {
	t.Helper()
	setDiagLogDir(dir)
	t.Cleanup(func() { setDiagLogDir("") })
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

// Without a configured directory the log writes nothing anywhere: no file is
// created in any directory a test could observe.
func TestDiagLogDisabledWritesNothing(t *testing.T) {
	setDiagLogDir("")
	dir := t.TempDir()
	diagLog("test-event", "key", "value")
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "diagnostics.log") {
				t.Fatalf("logging while disabled created %s in %s", e.Name(), dir)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "diagnostics.log")); !os.IsNotExist(err) {
		t.Fatalf("diagnostics.log exists after logging while disabled: stat err %v", err)
	}
}

// A line is the millisecond UTC time, the event, and the key=value pairs in
// the order they were given.
func TestDiagLogLineFormat(t *testing.T) {
	dir := t.TempDir()
	useDiagLogDir(t, dir)

	diagLog("test-event", "alpha", "1", "beta", "true", "gamma", "some page")

	lines := diagLogLines(readDiagLog(t, dir))
	if len(lines) != 1 {
		t.Fatalf("log lines = %v, want exactly one", lines)
	}
	line := lines[0]
	stamp := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z `)
	if !stamp.MatchString(line) {
		t.Fatalf("line %q does not start with a millisecond UTC time", line)
	}
	rest := stamp.ReplaceAllString(line, "")
	if rest != `test-event alpha=1 beta=true gamma="some page"` {
		t.Fatalf("line after the time = %q, want the event and its key=value pairs with the spaced value quoted", rest)
	}
}

// Values with whitespace or quotes are quoted and escaped, so one event
// never spans two lines or eats its neighbors; plain values stay bare.
func TestDiagLogValueQuoting(t *testing.T) {
	for _, tc := range []struct {
		value, want string
	}{
		{"plain", "plain"},
		{"page-1", "page-1"},
		{"two words", `"two words"`},
		{"tab\there", `"tab\there"`},
		{"quote\"inside", `"quote\"inside"`},
	} {
		if got := diagLogValue(tc.value); got != tc.want {
			t.Errorf("diagLogValue(%q) = %q, want %q", tc.value, got, tc.want)
		}
	}

	dir := t.TempDir()
	useDiagLogDir(t, dir)
	diagLog("test-event", "why", "line one\nline two")
	for _, line := range diagLogLines(readDiagLog(t, dir)) {
		if strings.Contains(line, "line one") && !strings.Contains(line, `\n`) {
			t.Fatalf("a newline inside a value broke the line: %q", line)
		}
	}
}

// A file at the rotation size is renamed to diagnostics.log.1 before the
// next line lands, and a previous .1 is replaced rather than kept.
func TestDiagLogRotation(t *testing.T) {
	dir := t.TempDir()
	useDiagLogDir(t, dir)
	path := filepath.Join(dir, "diagnostics.log")

	fill := func(marker byte) {
		t.Helper()
		buf := make([]byte, diagLogMaxSize)
		for i := range buf {
			buf[i] = marker
		}
		if err := os.WriteFile(path, buf, 0o644); err != nil {
			t.Fatalf("fill diagnostics.log: %v", err)
		}
	}

	// First rotation: the full file moves aside and the line starts fresh.
	fill('a')
	diagLog("test-event", "round", "1")
	rotated, err := os.ReadFile(path + ".1")
	if err != nil {
		t.Fatalf("diagnostics.log.1 missing after rotation: %v", err)
	}
	if len(rotated) != diagLogMaxSize || rotated[0] != 'a' {
		t.Fatalf("rotated file = %d bytes starting %q, want the %d-byte fill of 'a'", len(rotated), rotated[0], diagLogMaxSize)
	}
	if lines := diagLogLines(readDiagLog(t, dir)); len(lines) != 1 || !strings.Contains(lines[0], "round=1") {
		t.Fatalf("fresh log after rotation = %v, want the one new line", lines)
	}

	// Second rotation: the previous .1 is replaced, not appended or kept.
	fill('b')
	diagLog("test-event", "round", "2")
	rotated, err = os.ReadFile(path + ".1")
	if err != nil {
		t.Fatalf("diagnostics.log.1 missing after the second rotation: %v", err)
	}
	if len(rotated) != diagLogMaxSize || rotated[0] != 'b' {
		t.Fatalf("rotated file after the second rotation = %d bytes starting %q, want the %d-byte fill of 'b'", len(rotated), rotated[0], diagLogMaxSize)
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "diagnostics.log.") && e.Name() != "diagnostics.log.1" {
				t.Fatalf("stale rotation generation left behind: %s", e.Name())
			}
		}
	}
}

// A missing or unwritable directory drops the line silently: no panic, no
// error, nothing created.
func TestDiagLogSilentOnBadDirectory(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	useDiagLogDir(t, missing)
	diagLog("test-event", "key", "value")
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("logging created the missing directory: stat err %v", err)
	}

	// An unwritable directory: the write fails and nothing complains.
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatalf("chmod %s: %v", dir, err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	useDiagLogDir(t, dir)
	diagLog("test-event", "key", "value")
	if _, err := os.Stat(filepath.Join(dir, "diagnostics.log")); !os.IsNotExist(err) {
		t.Fatalf("diagnostics.log appeared in the unwritable directory: stat err %v", err)
	}
}

// Concurrent writers never interleave their lines: every line of the file is
// one whole event with its own key, and all of them land.
func TestDiagLogConcurrentWrites(t *testing.T) {
	dir := t.TempDir()
	useDiagLogDir(t, dir)

	const writers, perWriter = 8, 40
	var wg sync.WaitGroup
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range perWriter {
				diagLog("test-event", "line", fmt.Sprintf("w%03d-i%03d", w, i))
			}
		}()
	}
	wg.Wait()

	lineRe := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z test-event line=w\d{3}-i\d{3}$`)
	seen := map[string]bool{}
	lines := diagLogLines(readDiagLog(t, dir))
	for _, line := range lines {
		if !lineRe.MatchString(line) {
			t.Fatalf("line is not one whole event — writes interleaved or malformed: %q", line)
		}
		key := line[strings.Index(line, "line=")+len("line="):]
		if seen[key] {
			t.Fatalf("line %q written twice", key)
		}
		seen[key] = true
	}
	if len(lines) != writers*perWriter {
		t.Fatalf("log lines = %d, want %d — lines lost or duplicated", len(lines), writers*perWriter)
	}
}
