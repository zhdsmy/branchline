#!/usr/bin/env python3
"""Run the Go test suite sharded across parallel processes.

Uses only the Python 3 standard library. Run from the repository root:

    python3 scripts/test-shards.py [--race] [--shards N] [--timeout 30m]
        [--split PKG ...] [--pkg-shards PKG=N ...] [--durations FILE]
        [--keep-logs] [PKG ...]

The package patterns default to ./... and are expanded with `go list`.
Every package's top-level test names are collected with `go test -list '.*'`.
Packages named by --split (default ./internal/app) are divided into --shards
processes (default 4); --pkg-shards PKG=N divides PKG into N processes
(default ./internal/git=2, none with --race). Each shard runs
`go test -run '^(name1|name2|...)$'`; every other package runs as one process.

Shards are balanced by each test's seconds in earlier runs: longest first,
each into the shard with the smallest planned total. The seconds are kept
per mode (plain, race), package and top-level test in
branchline-test-durations.json in the git common directory (shared by all
worktrees; --durations FILE picks another file) and merged after every run
that was not interrupted. A race run without race data borrows the plain
data; a test without data costs its package's median; a package without
data is split by round-robin over the sorted test names.

All processes start at the same time, write `go test -json` output
to per-process log files in a temporary directory, and run with the default
SIGHUP disposition (this script is often invoked from environments where
SIGHUP is ignored, and tests must not inherit that).

After all processes finish, every listed test must have reported a result
(pass, fail or skip); a test with no result — the process crashed, timed out
or was killed — is a failure and is listed by name. The summary prints one
line per process, every failed test name, every missing test name, the
skipped tests, and a final PASS/FAIL line. Exit code 0 means everything
passed. On failure (or interruption) the log directory is kept and its path
printed; on success it is removed unless --keep-logs is given.

On Ctrl-C or SIGTERM only the child processes this script started are
terminated, each in its own process group; no process is matched by name.
"""

import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import re
import shutil
import signal
import statistics
import subprocess
import sys
import tempfile
import time

# Python resets signals it ignores itself for child processes, but a SIGHUP
# ignored by a parent of this script is inherited as ignored. This wrapper
# restores the default disposition and execs `go`, so the test binaries see
# the default SIGHUP no matter how the script itself was started. The exec
# keeps the PID and process group of the wrapper, so terminating the child's
# process group still reaches the whole tree.
EXEC_WRAPPER = ("import os,signal,sys;"
                "signal.signal(signal.SIGHUP, signal.SIG_DFL);"
                "os.execvpe(sys.argv[1], sys.argv[1:], os.environ)")


class ShardsError(Exception):
    """A setup problem that must fail the run before tests start."""


class Interrupted(Exception):
    """Ctrl-C or SIGTERM: child process groups have already been terminated."""


def expand_packages(patterns, required):
    """Expand `go list` patterns into sorted unique package import paths.

    A pattern that matches nothing makes `go list` exit non-zero. For the
    main package set that is fatal; for --split patterns it only means there
    is nothing to split, so a warning is printed and the empty set returned.
    """
    try:
        result = subprocess.run(
            [sys.executable, "-c", EXEC_WRAPPER, "go", "list"] + list(patterns),
            capture_output=True, text=True, timeout=300)
    except (OSError, subprocess.TimeoutExpired) as exc:
        if required:
            raise ShardsError(f"failed to run `go list`: {exc}")
        return set()
    if result.returncode != 0:
        detail = result.stderr.strip() or result.stdout.strip()
        if required:
            raise ShardsError(f"`go list {' '.join(patterns)}` failed: {detail}")
        print(f"test-shards: warning: `go list {' '.join(patterns)}` matched nothing "
              f"({detail}); nothing will be split", file=sys.stderr)
        return set()
    packages = []
    for line in result.stdout.splitlines():
        line = line.strip()
        if line and line not in packages:
            packages.append(line)
    if required and not packages:
        raise ShardsError(f"`go list {' '.join(patterns)}` matched no packages")
    return set(packages)


# Without -race, internal/git is the slowest single process unless split;
# with -race the split packages dominate and another process only adds
# contention, so it stays whole.
DEFAULT_PKG_SHARDS = ["./internal/git=2"]


def pkg_shard_counts(specs, race, packages, expand=expand_packages):
    """{package: shard count} from --pkg-shards PKG=N specs.

    specs None means the default: DEFAULT_PKG_SHARDS without race, none
    with race. Each PKG is expanded like a package pattern; packages not in
    this run are ignored.
    """
    if specs is None:
        specs = [] if race else DEFAULT_PKG_SHARDS
    counts = {}
    for spec in specs:
        pattern, separator, value = spec.rpartition("=")
        try:
            count = int(value)
        except ValueError:
            count = 0
        if not separator or not pattern or count < 1:
            raise ShardsError(f"--pkg-shards {spec!r}: expected PKG=N with N >= 1")
        for package in expand([pattern], required=False) & set(packages):
            counts[package] = count
    return counts


def go_test_args(race, extra):
    args = ["test", "-count=1"]
    if race:
        args.append("-race")
    return args + extra


def list_tests(packages, race):
    """List the top-level test names of every package, in parallel.

    Returns {package: (sorted names, error or None)}. Only lines starting
    with "Test" are test names; `go test -list` may also print examples,
    fuzz targets and the trailing `ok` line.
    """
    def one(package):
        args = go_test_args(race, ["-list", ".*", package])
        try:
            result = subprocess.run(
                [sys.executable, "-c", EXEC_WRAPPER, "go"] + args,
                capture_output=True, text=True, timeout=600)
        except (OSError, subprocess.TimeoutExpired) as exc:
            return package, [], f"failed to run `go test -list`: {exc}"
        if result.returncode != 0:
            detail = (result.stderr.strip() or result.stdout.strip())[:500]
            return package, [], f"`go test -list` exited {result.returncode}: {detail}"
        names = sorted(line.strip() for line in result.stdout.splitlines()
                       if line.startswith("Test"))
        return package, names, None

    workers = min(len(packages), 8) or 1
    with ThreadPoolExecutor(max_workers=workers) as pool:
        results = list(pool.map(one, sorted(packages)))
    return {package: (names, error) for package, names, error in results}


def assign_shards(names, count):
    """Round-robin the sorted names over `count` shards.

    Returns a list of at most `count` non-empty shard name lists; shard i
    gets every i-th name of the sorted order, so every listed test is in
    exactly one shard.
    """
    shards = []
    for index in range(min(count, len(names))):
        shard = names[index::count]
        if shard:
            shards.append(shard)
    return shards


def costs_for(names, durations):
    """{name: seconds} for every name, or None when none has a duration.

    A name without a duration costs the median of the known names'
    durations, so every listed test is planned and assigned.
    """
    known = [durations[name] for name in names if name in durations]
    if not known:
        return None
    fill = statistics.median(known)
    return {name: durations.get(name, fill) for name in names}


def planned_seconds(names, durations):
    """Sum of the names' durations (median-filled), or None without data."""
    costs = costs_for(names, durations)
    return None if costs is None else sum(costs.values())


def assign_shards_balanced(names, count, durations):
    """Longest-processing-time-first shards: (shards, planned seconds).

    Names are taken by duration, longest first (ties by name), each into
    the shard with the smallest planned total so far (ties to the lowest
    index); each shard's names are then sorted. The same names and
    durations always give the same plan. Without any duration for the
    names this is assign_shards with planned seconds None.
    """
    costs = costs_for(names, durations)
    if costs is None:
        return assign_shards(names, count), None
    slots = min(count, len(names))
    loads = [0.0] * slots
    shards = [[] for _ in range(slots)]
    for name in sorted(names, key=lambda name: (-costs[name], name)):
        index = min(range(slots), key=loads.__getitem__)
        loads[index] += costs[name]
        shards[index].append(name)
    pairs = [(sorted(shard), load) for shard, load in zip(shards, loads) if shard]
    return [shard for shard, _ in pairs], [load for _, load in pairs]


def run_pattern(names):
    """A `go test -run` pattern matching exactly the given test names."""
    return "^(" + "|".join(re.escape(name) for name in names) + ")$"


DURATIONS_NAME = "branchline-test-durations.json"
MODES = ("plain", "race")


def mode_key(race):
    return "race" if race else "plain"


def default_durations_path():
    """The shared durations file in the git common directory, or None.

    Every worktree of a repository shares the common directory, so they
    share one file; it is never part of the work tree.
    """
    try:
        result = subprocess.run(["git", "rev-parse", "--git-common-dir"],
                                capture_output=True, text=True, timeout=60)
    except (OSError, subprocess.TimeoutExpired):
        return None
    common = result.stdout.strip()
    if result.returncode != 0 or not common:
        return None
    return Path(os.getcwd(), common) / DURATIONS_NAME


def valid_durations(data):
    """Whether data is {mode: {package: {test: seconds}}} with known modes."""
    if not isinstance(data, dict):
        return False
    for mode, packages in data.items():
        if mode not in MODES or not isinstance(packages, dict):
            return False
        for tests in packages.values():
            if not isinstance(tests, dict):
                return False
            for seconds in tests.values():
                if isinstance(seconds, bool) or not isinstance(seconds, (int, float)):
                    return False
    return True


def load_durations(path):
    """Read the durations file: (data, warning or None).

    A missing file is empty data without a warning; an unreadable or
    malformed one is empty data with a warning, and is replaced by a valid
    file after the run.
    """
    try:
        text = Path(path).read_text()
    except FileNotFoundError:
        return {}, None
    except OSError as exc:
        return {}, f"ignoring unreadable durations file {path}: {exc}"
    try:
        data = json.loads(text)
    except ValueError as exc:
        return {}, f"ignoring unreadable durations file {path}: {exc}"
    if not valid_durations(data):
        return {}, f"ignoring unreadable durations file {path}: unexpected layout"
    return data, None


def lookup_durations(data, race, package):
    """{test: seconds} for package: (durations, borrowed from the other mode).

    The run's own mode comes first; a package without data in it borrows
    the other mode's. Only relative sizes within one package matter for
    balancing, so the race slowdown does not change the plan.
    """
    own, other = mode_key(race), mode_key(not race)
    tests = data.get(own, {}).get(package)
    if tests:
        return dict(tests), False
    tests = data.get(other, {}).get(package)
    if tests:
        return dict(tests), True
    return {}, False


def merge_durations(data, race, results):
    """New data with this run's {package: {test: seconds}} merged in.

    Tests with a result this run replace their old value; every other
    recorded test — not run this time — is kept.
    """
    merged = {mode: {package: dict(tests) for package, tests in packages.items()}
              for mode, packages in data.items()}
    packages = merged.setdefault(mode_key(race), {})
    for package, tests in results.items():
        if tests:
            packages.setdefault(package, {}).update(tests)
    return merged


def save_durations(path, data):
    """Write data atomically: a temporary file in the same directory, then
    os.replace, so concurrent runs from several worktrees never leave a
    partially written file."""
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    handle, temp = tempfile.mkstemp(prefix=path.name + ".", suffix=".tmp",
                                    dir=path.parent)
    try:
        with os.fdopen(handle, "w") as out:
            json.dump(data, out, indent=1, sort_keys=True)
            out.write("\n")
        os.replace(temp, path)
    except BaseException:
        try:
            os.unlink(temp)
        except OSError:
            pass
        raise


def parse_elapsed(text):
    """{test: Elapsed} of the top-level pass and fail events in `go test
    -json` output; subtests (names with "/") and skips are left out."""
    elapsed = {}
    for line in text.splitlines():
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            event = json.loads(line)
        except ValueError:
            continue
        test = event.get("Test")
        seconds = event.get("Elapsed")
        if (test and "/" not in test and event.get("Action") in ("pass", "fail")
                and isinstance(seconds, (int, float))):
            elapsed[test] = float(seconds)
    return elapsed


def sanitize(package):
    return re.sub(r"[^A-Za-z0-9._-]+", "_", package)


class Job:
    """One test process: a whole package or one shard of a split package."""

    def __init__(self, package, names, shard_index, shard_count, log_path):
        self.package = package
        self.names = list(names)      # tests this process must report
        self.shard_index = shard_index  # None for whole-package runs
        self.shard_count = shard_count
        self.log_path = log_path
        self.process = None
        self.returncode = None
        self.elapsed = 0.0
        self.planned = None           # planned seconds, None without data

    def label(self):
        if self.shard_index is None:
            return self.package
        return f"{self.package} shard {self.shard_index}/{self.shard_count}"

    def argv(self, race, timeout):
        args = go_test_args(race, ["-json", "-timeout", timeout])
        if self.shard_index is not None:
            args += ["-run", run_pattern(self.names)]
        return args + [self.package]

    def start(self, race, timeout):
        self.log_file = open(self.log_path, "w")
        self.started = time.monotonic()
        # start_new_session: every child is its own process group leader, so
        # os.killpg(pid) terminates exactly this child and its descendants.
        self.process = subprocess.Popen(
            [sys.executable, "-c", EXEC_WRAPPER, "go"] + self.argv(race, timeout),
            stdout=self.log_file, stderr=subprocess.STDOUT,
            start_new_session=True)

    def terminate_group(self):
        if self.process is not None:
            try:
                os.killpg(self.process.pid, signal.SIGKILL)
            except (ProcessLookupError, PermissionError):
                pass


def parse_events(text):
    """Parse `go test -json` output into test results.

    Returns (passed, failed, skipped, package_failed): sets of test names
    with a final result event — including subtests, which carry a "/" in
    their name — and whether the package itself failed. Non-JSON lines
    (crash trailers, build errors) carry no events and are ignored here;
    they stay in the log file.
    """
    passed, failed, skipped = set(), set(), set()
    package_failed = False
    for line in text.splitlines():
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            event = json.loads(line)
        except ValueError:
            continue
        action = event.get("Action")
        test = event.get("Test")
        if test:
            if action == "pass":
                passed.add(test)
            elif action == "fail":
                failed.add(test)
            elif action == "skip":
                skipped.add(test)
        elif action == "fail":
            package_failed = True
    return passed, failed, skipped, package_failed


def build_jobs(packages, split_counts, listed, log_dir, durations_for=None):
    """Plan the test processes: shards for split packages, whole otherwise.

    split_counts maps each package to split to its shard count;
    durations_for(package) gives that package's {test: seconds}.
    """
    jobs = []
    for package in sorted(packages):
        names, error = listed[package]
        durations = durations_for(package) if durations_for else {}
        count = split_counts.get(package)
        if count and not error and names:
            shards, loads = assign_shards_balanced(names, count, durations)
            for index, shard in enumerate(shards, 1):
                log_path = log_dir / f"{sanitize(package)}.shard{index}of{len(shards)}.log"
                job = Job(package, shard, index, len(shards), log_path)
                job.planned = loads[index - 1] if loads else None
                jobs.append(job)
        else:
            log_path = log_dir / f"{sanitize(package)}.log"
            job = Job(package, names, None, 0, log_path)
            job.planned = planned_seconds(names, durations)
            jobs.append(job)
    return jobs


def plan_summary(jobs, path, warning, borrowed, race):
    """One line naming how the split packages were divided."""
    split = sorted({job.package for job in jobs if job.shard_index is not None})
    balanced = sorted({job.package for job in jobs
                       if job.shard_index is not None and job.planned is not None})
    if not split:
        return "round-robin (no package is split)"
    if not balanced:
        if path is None:
            reason = "no durations: not in a git repository"
        elif warning:
            reason = f"unreadable durations file {path}"
        else:
            reason = f"no durations for the split packages in {path}"
        return f"round-robin ({reason})"
    line = f"balanced by durations ({path})"
    unbalanced = [package for package in split if package not in balanced]
    if unbalanced:
        line += f"; round-robin for {', '.join(unbalanced)} (no durations)"
    lent = [package for package in balanced if package in borrowed]
    if lent:
        line += (f"; {mode_key(race)} run uses {mode_key(not race)} "
                 f"durations for {', '.join(lent)}")
    return line


def record_durations(path, jobs, race):
    """Merge this run's top-level test seconds into the durations file.

    The file is read again just before the merge, so another run that
    finished in the meantime keeps its tests.
    """
    results = {}
    for job in jobs:
        try:
            text = job.log_path.read_text(errors="replace")
        except OSError:
            continue
        results.setdefault(job.package, {}).update(parse_elapsed(text))
    data, _ = load_durations(path)
    try:
        save_durations(path, merge_durations(data, race, results))
    except OSError as exc:
        print(f"test-shards: warning: cannot write durations file {path}: {exc}",
              file=sys.stderr)


def run_jobs(jobs, race, timeout):
    """Start all jobs at once and wait for them.

    On SIGTERM or Ctrl-C, terminate the process groups of the children this
    script started — never processes matched by name — and raise Interrupted.
    """
    interrupted = []

    def handler(signum, frame):
        interrupted.append(signum)
        for job in jobs:
            job.terminate_group()

    old_term = signal.signal(signal.SIGTERM, handler)
    old_int = signal.signal(signal.SIGINT, handler)
    try:
        for job in jobs:
            if interrupted:
                break
            job.start(race, timeout)
        # Poll instead of a sequential wait loop: a plain wait() chain would
        # measure every process at the moment the slowest one before it
        # finished, not at its own exit.
        pending = [job for job in jobs if job.process is not None]
        while pending and not interrupted:
            time.sleep(0.05)
            for job in list(pending):
                returncode = job.process.poll()
                if returncode is not None:
                    job.returncode = returncode
                    job.elapsed = time.monotonic() - job.started
                    job.log_file.close()
                    pending.remove(job)
        # Reap whatever is still running; after an interruption terminate
        # every started group once more in case a signal landed mid-Popen.
        if interrupted:
            for job in jobs:
                job.terminate_group()
        for job in jobs:
            if job.process is not None and job.returncode is None:
                job.returncode = job.process.wait()
                job.elapsed = time.monotonic() - job.started
                job.log_file.close()
    finally:
        signal.signal(signal.SIGTERM, old_term)
        signal.signal(signal.SIGINT, old_int)
    if interrupted:
        raise Interrupted()


def main():
    parser = argparse.ArgumentParser(
        description=__doc__,
        formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--race", action="store_true",
                        help="pass -race to every go test invocation")
    parser.add_argument("--shards", type=int, default=4, metavar="N",
                        help="number of shards per split package (default 4)")
    parser.add_argument("--timeout", default="30m", metavar="DURATION",
                        help="go test -timeout value (default 30m)")
    parser.add_argument("--split", nargs="+", default=None, metavar="PKG",
                        help="packages to shard by test name "
                             "(default ./internal/app); put positional PKG "
                             "arguments before this flag")
    parser.add_argument("--pkg-shards", action="append", default=None,
                        metavar="PKG=N",
                        help="split PKG into N shards (repeatable; N=1 runs it "
                             "whole); default ./internal/git=2 without --race, "
                             "none with --race")
    parser.add_argument("--durations", default=None, metavar="FILE",
                        help="per-test durations file (default "
                             f"{DURATIONS_NAME} in the git common directory)")
    parser.add_argument("--keep-logs", action="store_true",
                        help="keep the per-process log directory even on success")
    parser.add_argument("packages", nargs="*", metavar="PKG",
                        help="package patterns to test (default ./...)")
    arguments = parser.parse_args()

    if arguments.shards < 1:
        print("test-shards: --shards must be at least 1", file=sys.stderr)
        return 1

    patterns = arguments.packages or ["./..."]
    split_patterns = arguments.split if arguments.split is not None else ["./internal/app"]

    try:
        packages = expand_packages(patterns, required=True)
        split_packages = expand_packages(split_patterns, required=False) & packages
        split_counts = {package: arguments.shards for package in split_packages}
        for package, count in pkg_shard_counts(
                arguments.pkg_shards, arguments.race, packages).items():
            if count == 1:
                split_counts.pop(package, None)
            else:
                split_counts[package] = count
    except ShardsError as error:
        print(f"test-shards: {error}", file=sys.stderr)
        return 1

    print(f"test-shards: listing tests of {len(packages)} packages"
          + (" (race)" if arguments.race else ""))
    listed = list_tests(packages, arguments.race)
    list_errors = {pkg: error for pkg, (names, error) in listed.items() if error}
    for package in sorted(list_errors):
        print(f"test-shards: warning: {package}: cannot list tests "
              f"({list_errors[package]}); running the package whole, "
              "individual results cannot be verified", file=sys.stderr)

    if arguments.durations:
        durations_path = Path(arguments.durations)
    else:
        durations_path = default_durations_path()
    durations, durations_warning = {}, None
    if durations_path is None:
        print("test-shards: warning: no git directory; durations are not "
              "recorded (use --durations FILE)", file=sys.stderr)
    else:
        durations, durations_warning = load_durations(durations_path)
        if durations_warning:
            print(f"test-shards: warning: {durations_warning}", file=sys.stderr)
    borrowed = set()

    def durations_for(package):
        tests, borrow = lookup_durations(durations, arguments.race, package)
        if borrow:
            borrowed.add(package)
        return tests

    log_dir = Path(tempfile.mkdtemp(prefix="branchline-test-shards-"))
    jobs = build_jobs(packages, split_counts, listed, log_dir, durations_for)
    print("test-shards: shard plan: " + plan_summary(
        jobs, durations_path, durations_warning, borrowed, arguments.race))
    total = sum(len(names) for names, error in listed.values() if not error)
    shards_note = ""
    if split_counts:
        shards_note = "; splitting " + ", ".join(
            f"{package} into {split_counts[package]} shards"
            for package in sorted(split_counts))
    print(f"test-shards: running {len(jobs)} processes, {total} tests{shards_note}")

    started = time.monotonic()
    try:
        run_jobs(jobs, arguments.race, arguments.timeout)
    except Interrupted:
        print(f"test-shards: interrupted; child process groups terminated; "
              f"logs kept: {log_dir}")
        return 1
    wall = time.monotonic() - started

    # Collect results: every listed test of a package must have reported
    # pass, fail or skip in one of that package's processes. Verification is
    # against the listed names, not the shard assignment — a test dropped
    # from the assignment must surface as missing, not pass silently.
    missing = []
    failed_names = []
    skipped_names = []
    process_failures = 0
    for job in sorted(jobs, key=lambda j: (j.package, j.shard_index or 0)):
        planned = "" if job.planned is None else f", planned {job.planned:.1f} s"
        print(f"{job.label()}: {len(job.names)} tests, "
              f"exit {job.returncode}, {job.elapsed:.1f} s{planned}")
        if job.returncode != 0:
            process_failures += 1
    if durations_path is not None:
        record_durations(durations_path, jobs, arguments.race)
    for package in sorted(packages):
        names, error = listed[package]
        if error:
            continue
        reported = set()
        for job in jobs:
            if job.package != package:
                continue
            try:
                text = job.log_path.read_text(errors="replace")
            except OSError:
                text = ""
            passed, failed, skipped, _ = parse_events(text)
            reported |= passed | failed | skipped
            failed_names.extend(f"{package}.{name}" for name in sorted(failed))
            skipped_names.extend(f"{package}.{name}" for name in sorted(skipped))
        for name in names:
            if name not in reported:
                missing.append(f"{package}.{name}")

    if failed_names:
        print("--- FAIL tests:")
        for name in failed_names:
            print(f"  {name}")
    if missing:
        print("--- missing results (listed but never reported):")
        for name in sorted(missing):
            print(f"  {name}")
    if skipped_names:
        print(f"--- SKIP ({len(skipped_names)}):")
        for name in skipped_names:
            print(f"  {name}")

    ok = not failed_names and not missing and process_failures == 0
    if ok:
        print(f"PASS {total} tests in {wall:.1f} s")
        if arguments.keep_logs:
            print(f"logs kept: {log_dir}")
        else:
            shutil.rmtree(log_dir, ignore_errors=True)
        return 0

    parts = []
    if failed_names:
        parts.append(f"{len(failed_names)} failed")
    if missing:
        parts.append(f"{len(missing)} missing")
    if process_failures:
        parts.append(f"{process_failures} process failures")
    detail = f" ({', '.join(parts)})" if parts else ""
    print(f"FAIL of {total} tests in {wall:.1f} s{detail}")
    print(f"logs kept: {log_dir}")
    return 1


if __name__ == "__main__":
    sys.exit(main())
