package app

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The ssh-folder-browser and scan-repositories screenshot scenes paint
// their fixed paths into the capture, so they cannot move to per-test
// directories: both prepare /tmp trees with well-known names. Two test
// processes running the suite at once used to delete each other's tree —
// one process's cleanup ran while the other still listed the folder, and
// the capture failed with the server answering the folder did not exist.
// A cross-process exclusive lock on one shared file serializes the fixed
// trees. The file itself is never removed: deleting it would let the next
// process lock a different file than the one a concurrent process is
// still holding.
const screenshotFixedLockFile = "/tmp/branchline-test-screenshot-fixed.lock"

// screenshotLockTimeout bounds how long one process waits for another to
// finish its fixed-tree scene. The scenes capture in seconds, so two
// minutes covers a heavily loaded machine; a holder that never releases
// is a bug the failure names with the lock file's path.
const screenshotLockTimeout = 2 * time.Minute

// acquireScreenshotFixedLock takes the cross-process exclusive lock that
// serializes the fixed-tree screenshot scenes, waiting for the current
// holder up to screenshotLockTimeout. dir is the fixed tree the lock
// protects: the release the cleanup runs checks the tree is already gone,
// so a release ordered before the tree's removal fails the test. The
// cleanup is registered the moment the lock is taken, so a scene calling
// this first releases the lock after the cleanups it registers
// afterwards — Go runs cleanups last-in first-out.
func acquireScreenshotFixedLock(t *testing.T, dir string) {
	t.Helper()
	acquireScreenshotFixedLockWith(t, dir, t.Errorf)
}

func acquireScreenshotFixedLockWith(t *testing.T, dir string, reportExisting func(format string, args ...any)) {
	t.Helper()
	f, err := os.OpenFile(screenshotFixedLockFile, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatalf("open screenshot fixed-path lock file %s: %v", screenshotFixedLockFile, err)
	}
	deadline := time.Now().Add(screenshotLockTimeout)
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			t.Fatalf("lock screenshot fixed-path lock file %s: %v", screenshotFixedLockFile, err)
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			t.Fatalf("timed out after %s waiting for screenshot fixed-path lock file %s", screenshotLockTimeout, screenshotFixedLockFile)
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Cleanup(func() {
		if _, statErr := os.Stat(dir); statErr == nil {
			reportExisting("screenshot fixed-path lock on %s released while the protected directory %s still exists; the lock cleanup must run after the cleanup removing the tree", screenshotFixedLockFile, dir)
		}
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	})
}

// screenshotLockProbeEnv marks a child copy of this test binary as a lock
// probe, as the orphan tests mark their victims: the probe runs nowhere
// else, and in a direct run its test skips.
const screenshotLockProbeEnv = "BRANCHLINE_SCREENSHOT_LOCK_PROBE"

// screenshotLockProbeResult is the single-word answer the probe prints
// about its one non-blocking lock attempt.
const (
	screenshotLockProbeBusy     = "busy"
	screenshotLockProbeAcquired = "acquired"
)

// TestScreenshotFixedLockProbeHelper is not a test: it runs only as a
// child process of the fixed-lock tests (a re-executed test binary with
// the probe environment variable set), tries the lock once without
// blocking, and prints the outcome as one SCREENSHOT_LOCK_PROBE line. The
// probe never waits for the lock, so it cannot deadlock with a concurrent
// screenshot run holding it. Exiting releases the lock when the attempt
// succeeded.
func TestScreenshotFixedLockProbeHelper(t *testing.T) {
	if os.Getenv(screenshotLockProbeEnv) != "1" {
		t.Skip("helper process for the fixed-lock tests, not a standalone test")
	}
	f, err := os.OpenFile(screenshotFixedLockFile, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		fmt.Printf("SCREENSHOT_LOCK_PROBE error=open: %v\n", err)
		return
	}
	defer func() { _ = f.Close() }()
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	switch {
	case err == nil:
		fmt.Println("SCREENSHOT_LOCK_PROBE acquired")
	case errors.Is(err, syscall.EWOULDBLOCK):
		fmt.Println("SCREENSHOT_LOCK_PROBE busy")
	default:
		fmt.Printf("SCREENSHOT_LOCK_PROBE error=flock: %v\n", err)
	}
}

// probeScreenshotFixedLock re-executes this test binary as a one-shot
// probe and returns its answer about the fixed-path lock.
func probeScreenshotFixedLock(t *testing.T) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run", "^TestScreenshotFixedLockProbeHelper$")
	cmd.Env = append(os.Environ(), screenshotLockProbeEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("lock probe process failed: %v\noutput:\n%s", err, out)
	}
	for line := range strings.Lines(string(out)) {
		if answer, ok := strings.CutPrefix(strings.TrimSpace(line), "SCREENSHOT_LOCK_PROBE "); ok {
			return answer
		}
	}
	t.Fatalf("lock probe printed no SCREENSHOT_LOCK_PROBE line; output:\n%s", out)
	return ""
}

// expectLockProbe asserts the probe's one-shot answer, treating the
// probe's own error reports as test failures so a broken probe never
// passes as "busy".
func expectLockProbe(t *testing.T, want, context string) {
	t.Helper()
	got := probeScreenshotFixedLock(t)
	if strings.HasPrefix(got, "error=") {
		t.Fatalf("lock probe itself failed during %s: %s", context, got)
	}
	if got != want {
		t.Fatalf("lock probe %s = %q, want %q", context, got, want)
	}
}

// expectLockProbeWithin retries the one-shot probe until it answers want
// or the timeout expires. Only the answer acquired is ever waited on:
// busy is the state the tests assert while their own process holds the
// lock, which no outside user of the lock can produce, so one probe
// answers it. acquired can briefly belong to another machine-local test
// process serializing its own scene through the same lock; waiting a
// little keeps that overlap from failing a correct test, while a leaked
// lock still fails because its holder never lets go.
func expectLockProbeWithin(t *testing.T, want, context string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		got := probeScreenshotFixedLock(t)
		if strings.HasPrefix(got, "error=") {
			t.Fatalf("lock probe itself failed during %s: %s", context, got)
		}
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("lock probe %s = %q after %s, want %q", context, got, timeout, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// The fixed-path lock is exclusive across processes: a one-shot probe in
// a child copy of this test binary finds the lock busy while this process
// holds it through the helper the scenes use, and acquires it once the
// holding subtest's cleanup has run. The probe itself never waits on the
// lock, so this test cannot deadlock with a concurrent screenshot run.
func TestScreenshotFixedLockExcludesOtherProcesses(t *testing.T) {
	absent := "/tmp/branchline-test-screenshot-lock-never-created"
	if _, err := os.Stat(absent); !os.IsNotExist(err) {
		t.Fatalf("test precondition: %s must not exist", absent)
	}

	t.Run("hold", func(t *testing.T) {
		acquireScreenshotFixedLock(t, absent)
		expectLockProbe(t, screenshotLockProbeBusy, "while held")
	})
	expectLockProbeWithin(t, screenshotLockProbeAcquired, "after release", 30*time.Second)
}

// Releasing the fixed-path lock while its protected directory still exists
// reports the ordering error before unlocking and still releases the lock so
// later tests are not stranded.
func TestScreenshotFixedLockChecksDirBeforeRelease(t *testing.T) {
	stillPresent := t.TempDir()
	var reported string
	probedBusyDuringCheck := false

	t.Run("dir-still-exists", func(t *testing.T) {
		acquireScreenshotFixedLockWith(t, stillPresent, func(format string, args ...any) {
			reported = fmt.Sprintf(format, args...)
			expectLockProbe(t, screenshotLockProbeBusy, "while checking existing dir before unlock")
			probedBusyDuringCheck = true
		})
	})
	if !probedBusyDuringCheck || !strings.Contains(reported, stillPresent) || !strings.Contains(reported, screenshotFixedLockFile) {
		t.Fatalf("expected pre-release error naming %q and %q while lock held, got probedBusy=%v msg=%q", stillPresent, screenshotFixedLockFile, probedBusyDuringCheck, reported)
	}
	expectLockProbeWithin(t, screenshotLockProbeAcquired, "after reporting existing dir", 30*time.Second)
}

// The ssh-folder-browser scene holds the fixed-path lock for the whole
// life of its subtest: setup takes the lock before first touching the
// fixed tree, and the cleanup ordering releases it only after the tree is
// removed. Running the scene's own setup here — rather than a copy of it —
// is what keeps this test honest when the scene changes.
func TestScreenshotSSHFolderBrowserHoldsFixedLock(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skipf("UI screenshot scenes require darwin CoreText + SF Symbols rendering (current GOOS=%s)", runtime.GOOS)
	}

	t.Run("scene", func(t *testing.T) {
		setupScreenshotSSHFolderBrowser(t)
		expectLockProbe(t, screenshotLockProbeBusy, "during ssh-folder-browser scene")
	})
	expectLockProbeWithin(t, screenshotLockProbeAcquired, "after ssh-folder-browser scene", 30*time.Second)
}

// The scan-repositories scene holds the fixed-path lock for the whole
// life of its subtest, as the ssh-folder-browser scene does.
func TestScreenshotScanRepositoriesHoldsFixedLock(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skipf("UI screenshot scenes require darwin CoreText + SF Symbols rendering (current GOOS=%s)", runtime.GOOS)
	}

	t.Run("scene", func(t *testing.T) {
		setupScreenshotScanRepositories(t)
		expectLockProbe(t, screenshotLockProbeBusy, "during scan-repositories scene")
	})
	expectLockProbeWithin(t, screenshotLockProbeAcquired, "after scan-repositories scene", 30*time.Second)
}
