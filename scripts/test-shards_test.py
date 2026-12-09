#!/usr/bin/env python3
"""Tests for scripts/test-shards.py.

Uses only the Python 3 standard library. The end-to-end tests build a small
self-contained Go module in a temporary directory — passing tests, a skipped
test, a failing test, one that kills its process with os.Exit, and one that
checks SIGHUP is not ignored — and run scripts/test-shards.py on it. The
module has no external dependencies and never touches the network. TMPDIR
is redirected into the temporary directory so log directories never leak.
"""

import importlib.util
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest

SCRIPT_DIR = Path(__file__).resolve().parent

spec = importlib.util.spec_from_file_location(
    "test_shards", SCRIPT_DIR / "test-shards.py")
shards = importlib.util.module_from_spec(spec)
spec.loader.exec_module(shards)

SCRIPT = SCRIPT_DIR / "test-shards.py"

GO_MOD = """\
module example.com/shardtoy

go 1.21
"""

PKG_OK = """\
package pkgok

import (
	"os/signal"
	"syscall"
	"testing"
)

func TestAlpha(t *testing.T) {}

func TestBeta(t *testing.T) { t.Skip("beta skipped") }

func TestGamma(t *testing.T) {}

// Test binaries must see the default SIGHUP disposition even when the
// script's own parent ignores it; several tests in the real suite depend
// on a HUP actually terminating a process.
func TestHupDefault(t *testing.T) {
	if signal.Ignored(syscall.SIGHUP) {
		t.Fatal("SIGHUP is ignored")
	}
}
"""

PKG_FAIL = """\
package pkgfail

import "testing"

func TestBad(t *testing.T) { t.Fatal("bad failure") }

func TestGood(t *testing.T) {}
"""

# TestSurvivor is in a file sorting before the crashing one, so it always
# runs and reports before os.Exit kills the test binary.
PKG_CRASH_SURVIVOR = """\
package pkgcrash

import "testing"

func TestSurvivor(t *testing.T) {}
"""

PKG_CRASH_CRASH = """\
package pkgcrash

import (
	"os"
	"testing"
)

func TestCrash(t *testing.T) { os.Exit(1) }
"""

# TestShardAA starts with TestShardA: a -run pattern that is not anchored
# and exact would run TestShardAA in TestShardA's shard too, and the
# union-exactly-once check would catch it.
PKG_SHARD = """\
package pkgshard

import "testing"

func TestShardA(t *testing.T)  {}
func TestShardAA(t *testing.T) {}
func TestShardB(t *testing.T)  {}
func TestShardC(t *testing.T)  {}
func TestShardD(t *testing.T)  {}
func TestShardE(t *testing.T)  {}
"""

# Sleeps of distinct lengths, so a second run balances by real durations:
# over two shards TestSlow belongs alone, the other three together.
PKG_TIMED = """\
package pkgtimed

import (
	"testing"
	"time"
)

func TestSlow(t *testing.T)  { time.Sleep(600 * time.Millisecond) }
func TestMid(t *testing.T)   { time.Sleep(200 * time.Millisecond) }
func TestFast1(t *testing.T) { time.Sleep(100 * time.Millisecond) }
func TestFast2(t *testing.T) { time.Sleep(100 * time.Millisecond) }
"""

PKG_FILES = {
    "pkgok/ok_test.go": PKG_OK,
    "pkgtimed/timed_test.go": PKG_TIMED,
    "pkgfail/fail_test.go": PKG_FAIL,
    "pkgcrash/a_survivor_test.go": PKG_CRASH_SURVIVOR,
    "pkgcrash/z_crash_test.go": PKG_CRASH_CRASH,
    "pkgshard/shard_test.go": PKG_SHARD,
}


def write_file(path, content):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(content)


class ToyModuleCase(unittest.TestCase):
    """A temporary Go module with the fixture packages above."""

    def setUp(self):
        self.tempdir = tempfile.mkdtemp(prefix="test-shards-test-")
        self.addCleanup(shutil.rmtree, self.tempdir, True)
        self.module = Path(self.tempdir) / "toy"
        self.module.mkdir()
        write_file(self.module / "go.mod", GO_MOD)
        for relative, content in PKG_FILES.items():
            write_file(self.module / relative, content)
        # Log directories go inside the test tempdir so nothing leaks even
        # when a run keeps them.
        self.log_tmp = Path(self.tempdir) / "tmp"
        self.log_tmp.mkdir()

    def run_script(self, *args, ignore_sighup=False):
        """Run scripts/test-shards.py on the toy module.

        With ignore_sighup, the script is started through a wrapper that
        ignores SIGHUP first, simulating a parent process (or harness) that
        leaves SIGHUP ignored; the test binaries must still see the default
        disposition.
        """
        env = dict(os.environ)
        env["TMPDIR"] = str(self.log_tmp)
        # Never find a repository above the test tempdir: without
        # --durations the script looks for the git common directory.
        env["GIT_CEILING_DIRECTORIES"] = self.tempdir
        command = [sys.executable, str(SCRIPT)] + list(args)
        if ignore_sighup:
            wrapper = ("import os,signal,sys;"
                       "signal.signal(signal.SIGHUP, signal.SIG_IGN);"
                       "os.execvpe(sys.argv[1], sys.argv[1:], os.environ)")
            command = [sys.executable, "-c", wrapper] + command
        return subprocess.run(command, cwd=self.module, env=env,
                              capture_output=True, text=True, timeout=600)

    def kept_log_dirs(self):
        return sorted(self.log_tmp.glob("branchline-test-shards-*"))


class HelpersTest(unittest.TestCase):
    def test_assign_shards_disjoint_complete_sorted(self):
        names = sorted(f"TestN{i}" for i in range(10))
        result = shards.assign_shards(names, 3)
        self.assertEqual(len(result), 3)
        union = sorted(name for shard in result for name in shard)
        self.assertEqual(union, names, "shards must partition the names")
        for shard in result:
            self.assertEqual(shard, sorted(shard), "shards keep sorted order")
            self.assertTrue(shard, "no empty shards")

    def test_assign_shards_fewer_names_than_shards(self):
        result = shards.assign_shards(["TestA", "TestB"], 4)
        self.assertEqual(result, [["TestA"], ["TestB"]])

    def test_assign_shards_round_robin(self):
        result = shards.assign_shards(["TestA", "TestB", "TestC", "TestD"], 2)
        self.assertEqual(result, [["TestA", "TestC"], ["TestB", "TestD"]])

    def test_run_pattern_anchored_and_exact(self):
        pattern = shards.run_pattern(["TestA", "TestBB"])
        compiled = re.compile(pattern)
        self.assertTrue(compiled.fullmatch("TestA"))
        self.assertTrue(compiled.fullmatch("TestBB"))
        self.assertIsNone(compiled.fullmatch("TestAB"),
                          "the alternation must not recombine names")
        self.assertIsNone(compiled.fullmatch("TestAA"),
                          "TestA must not match TestAA as a prefix")
        # ^(...)$ anchors each alternative, so no substring matches either.
        self.assertIsNone(compiled.search("xTestA"))

    def test_run_pattern_escapes_regex_specials(self):
        # Go test names cannot contain regex metacharacters, but the
        # escaping must be correct regardless: a name like "TestA.B" must
        # match only itself, never "TestAXB".
        pattern = shards.run_pattern(["TestA.B", "TestC+"])
        compiled = re.compile(pattern)
        self.assertTrue(compiled.fullmatch("TestA.B"))
        self.assertIsNone(compiled.fullmatch("TestAXB"))
        self.assertTrue(compiled.fullmatch("TestC+"))
        self.assertIsNone(compiled.fullmatch("TestC"))

    def test_parse_events(self):
        events = [
            {"Action": "pass", "Test": "TestAlpha"},
            {"Action": "output", "Test": "TestBeta", "Output": "--- SKIP: x\n"},
            {"Action": "skip", "Test": "TestBeta"},
            {"Action": "fail", "Test": "TestBad"},
            {"Action": "pass", "Test": "TestN/sub"},
            {"Action": "fail"},  # package-level fail: no Test key
        ]
        text = "\n".join(json.dumps(event) for event in events)
        text += "\nFAIL\n"  # non-JSON crash trailer lines are ignored
        passed, failed, skipped, package_failed = shards.parse_events(text)
        self.assertEqual(passed, {"TestAlpha", "TestN/sub"})
        self.assertEqual(failed, {"TestBad"})
        self.assertEqual(skipped, {"TestBeta"})
        self.assertTrue(package_failed)


class BalancedShardsTest(unittest.TestCase):
    DURATIONS = {"TestA": 5.0, "TestB": 4.0, "TestC": 3.0,
                 "TestD": 3.0, "TestE": 2.0, "TestF": 1.0}

    def test_longest_first_into_least_loaded_shard(self):
        names = sorted(self.DURATIONS)
        result, loads = shards.assign_shards_balanced(names, 2, self.DURATIONS)
        # A5→0, B4→1, C3→1 (C before D on the tie), D3→0, E2→1, F1→0.
        self.assertEqual(result, [["TestA", "TestD", "TestF"],
                                  ["TestB", "TestC", "TestE"]])
        self.assertEqual(loads, [9.0, 9.0])

    def test_same_input_same_plan(self):
        names = sorted(self.DURATIONS)
        first = shards.assign_shards_balanced(names, 3, self.DURATIONS)
        second = shards.assign_shards_balanced(list(reversed(names)), 3,
                                               dict(self.DURATIONS))
        self.assertEqual(first, second)

    def test_missing_test_costs_the_median_and_is_assigned(self):
        names = ["TestA", "TestB", "TestC", "TestD"]
        durations = {"TestA": 10.0, "TestB": 2.0, "TestD": 4.0, "TestOld": 99.0}
        result, loads = shards.assign_shards_balanced(names, 2, durations)
        # Median of the listed tests' known seconds (10, 2, 4) is 4: A10→0,
        # C4→1 (C before D on the tie), D4→1, B2→1.
        self.assertEqual(result, [["TestA"], ["TestB", "TestC", "TestD"]])
        self.assertEqual(loads, [10.0, 10.0])
        self.assertEqual(sorted(n for s in result for n in s), names)

    def test_no_data_is_round_robin(self):
        names = sorted(f"TestN{i}" for i in range(7))
        result, loads = shards.assign_shards_balanced(names, 3, {"TestX": 1.0})
        self.assertEqual(result, shards.assign_shards(names, 3))
        self.assertIsNone(loads)

    def test_fewer_names_than_shards(self):
        result, loads = shards.assign_shards_balanced(
            ["TestA", "TestB"], 4, {"TestA": 1.0, "TestB": 2.0})
        self.assertEqual(result, [["TestB"], ["TestA"]])
        self.assertEqual(loads, [2.0, 1.0])

    def test_planned_seconds_fills_median(self):
        self.assertEqual(shards.planned_seconds(
            ["TestA", "TestB", "TestC"], {"TestA": 1.0, "TestB": 3.0}), 6.0)
        self.assertIsNone(shards.planned_seconds(["TestA"], {}))


class DurationsFileTest(unittest.TestCase):
    PKG = "example.com/p"

    def setUp(self):
        self.tempdir = Path(tempfile.mkdtemp(prefix="test-shards-durations-"))
        self.addCleanup(shutil.rmtree, self.tempdir, True)
        self.path = self.tempdir / "durations.json"

    def test_own_mode_first(self):
        data = {"plain": {self.PKG: {"TestA": 1.0}},
                "race": {self.PKG: {"TestA": 3.0}}}
        self.assertEqual(shards.lookup_durations(data, True, self.PKG),
                         ({"TestA": 3.0}, False))
        self.assertEqual(shards.lookup_durations(data, False, self.PKG),
                         ({"TestA": 1.0}, False))

    def test_race_borrows_plain(self):
        data = {"plain": {self.PKG: {"TestA": 1.0}}}
        self.assertEqual(shards.lookup_durations(data, True, self.PKG),
                         ({"TestA": 1.0}, True))
        self.assertEqual(shards.lookup_durations(data, True, "example.com/q"),
                         ({}, False))

    def test_missing_file_is_empty_without_warning(self):
        self.assertEqual(shards.load_durations(self.path), ({}, None))

    def test_bad_file_is_empty_with_warning(self):
        for content in ["not json", "[1, 2]", '{"plain": {"p": {"TestA": "x"}}}',
                        '{"other": {}}']:
            self.path.write_text(content)
            data, warning = shards.load_durations(self.path)
            self.assertEqual(data, {}, content)
            self.assertIsNotNone(warning, content)

    def test_merge_keeps_tests_that_did_not_run(self):
        data = {"plain": {self.PKG: {"TestA": 1.0, "TestB": 2.0},
                          "example.com/q": {"TestQ": 7.0}},
                "race": {self.PKG: {"TestA": 9.0}}}
        merged = shards.merge_durations(
            data, False, {self.PKG: {"TestA": 3.0, "TestC": 4.0}})
        self.assertEqual(merged, {
            "plain": {self.PKG: {"TestA": 3.0, "TestB": 2.0, "TestC": 4.0},
                      "example.com/q": {"TestQ": 7.0}},
            "race": {self.PKG: {"TestA": 9.0}}})

    def test_save_round_trips_and_leaves_no_temp_files(self):
        data = {"race": {self.PKG: {"TestA": 1.5}}}
        shards.save_durations(self.path, data)
        self.assertEqual(shards.load_durations(self.path), (data, None))
        self.assertEqual([p.name for p in self.tempdir.iterdir()],
                         ["durations.json"])

    def test_parse_elapsed_top_level_pass_and_fail_only(self):
        events = [
            {"Action": "pass", "Test": "TestA", "Elapsed": 1.25},
            {"Action": "fail", "Test": "TestB", "Elapsed": 2.5},
            {"Action": "skip", "Test": "TestC", "Elapsed": 0.1},
            {"Action": "pass", "Test": "TestA/sub", "Elapsed": 1.0},
            {"Action": "pass", "Elapsed": 9.0},
        ]
        text = "\n".join(json.dumps(event) for event in events) + "\nFAIL\n"
        self.assertEqual(shards.parse_elapsed(text),
                         {"TestA": 1.25, "TestB": 2.5})


class PkgShardsTest(unittest.TestCase):
    GIT = "example.com/m/internal/git"
    APP = "example.com/m/internal/app"

    def expand(self, patterns, required):
        table = {"./internal/git": {self.GIT}, "./internal/app": {self.APP},
                 "./internal/...": {self.GIT, self.APP}}
        return set().union(*(table.get(p, set()) for p in patterns))

    def test_default_splits_git_in_two_without_race(self):
        self.assertEqual(shards.pkg_shard_counts(
            None, False, {self.GIT, self.APP}, self.expand), {self.GIT: 2})

    def test_default_keeps_git_whole_with_race(self):
        self.assertEqual(shards.pkg_shard_counts(
            None, True, {self.GIT, self.APP}, self.expand), {})

    def test_explicit_replaces_default_and_expands(self):
        self.assertEqual(shards.pkg_shard_counts(
            ["./internal/...=3"], False, {self.GIT, self.APP}, self.expand),
            {self.GIT: 3, self.APP: 3})
        self.assertEqual(shards.pkg_shard_counts(
            ["./internal/app=5"], False, {self.GIT, self.APP}, self.expand),
            {self.APP: 5})

    def test_packages_not_run_are_ignored(self):
        self.assertEqual(shards.pkg_shard_counts(
            ["./internal/git=2", "./nothing=4"], False, {self.APP}, self.expand),
            {})

    def test_bad_spec_is_an_error(self):
        for spec in ["./internal/git", "./internal/git=0", "=2", "./x=two"]:
            with self.assertRaises(shards.ShardsError, msg=spec):
                shards.pkg_shard_counts([spec], False, {self.GIT}, self.expand)


class EndToEndTest(ToyModuleCase):
    def test_all_pass_exit_zero_and_count(self):
        result = self.run_script("./pkgok", "--split", "./pkgok", "--shards", "2")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        match = re.search(r"^PASS (\d+) tests in ", result.stdout, re.MULTILINE)
        self.assertIsNotNone(match, result.stdout)
        self.assertEqual(int(match.group(1)), 4,
                         "pkgok has 4 top-level tests")
        self.assertIn("--- SKIP (1):", result.stdout)
        self.assertIn("example.com/shardtoy/pkgok.TestBeta", result.stdout)
        self.assertEqual(self.kept_log_dirs(), [],
                         "a successful run must remove its log directory")

    def test_failure_exit_one_and_name_reported(self):
        result = self.run_script("./pkgfail")
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("--- FAIL tests:", result.stdout)
        self.assertIn("example.com/shardtoy/pkgfail.TestBad", result.stdout)
        self.assertNotIn("pkgfail.TestGood\n", result.stdout,
                         "the passing test is neither failed nor missing")
        self.assertTrue(self.kept_log_dirs(),
                        "a failed run must keep its log directory")

    def test_crash_missing_results_listed(self):
        result = self.run_script("./pkgcrash")
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("--- missing results", result.stdout)
        self.assertIn("example.com/shardtoy/pkgcrash.TestCrash", result.stdout,
                      "the crashing test never reports a result")
        missing_section = result.stdout.split("--- missing results")[1]
        self.assertNotIn("TestSurvivor", missing_section,
                         "TestSurvivor runs before the crash and reports pass")

    def test_shard_union_exactly_the_listed_tests(self):
        result = self.run_script("./pkgshard", "--split", "./pkgshard",
                                 "--shards", "3", "--keep-logs")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        match = re.search(r"^logs kept: (.+)$", result.stdout, re.MULTILINE)
        self.assertIsNotNone(match, result.stdout)
        log_dir = Path(match.group(1).strip())

        names = ["TestShardA", "TestShardAA", "TestShardB",
                 "TestShardC", "TestShardD", "TestShardE"]
        # Six tests over three shards: two tests per shard, three logs.
        logs = sorted(log_dir.glob("*.log"))
        self.assertEqual(len(logs), 3, result.stdout)
        occurrences = {name: 0 for name in names}
        for log in logs:
            text = log.read_text()
            self.assertIn("shard", log.name)
            passed, failed, skipped, _ = shards.parse_events(text)
            self.assertEqual(failed | skipped, set(), text)
            top_level = {name for name in passed if "/" not in name}
            self.assertEqual(len(top_level), 2,
                             f"{log.name} should hold one shard of two tests")
            for name in top_level:
                self.assertIn(name, occurrences,
                              f"unlisted test {name} ran in {log.name}")
                occurrences[name] += 1
        for name in names:
            self.assertEqual(occurrences[name], 1,
                             f"{name} ran {occurrences[name]} times; "
                             "shards must partition the listed tests exactly, "
                             "and TestShardA must not also match TestShardAA")

    def test_sighup_default_in_children(self):
        # Start the script with SIGHUP ignored, like a harness that ignores
        # it; the test checking signal.Ignored(SIGHUP) must still pass.
        result = self.run_script("./pkgok", ignore_sighup=True)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("PASS 4 tests", result.stdout)


class DurationsEndToEndTest(ToyModuleCase):
    TIMED = "example.com/shardtoy/pkgtimed"

    def durations(self):
        return Path(self.tempdir) / "state" / "durations.json"

    def read_durations(self):
        return json.loads(self.durations().read_text())

    def test_second_run_balances_by_first_run_durations(self):
        args = ["./pkgtimed", "--split", "./pkgtimed", "--shards", "2",
                "--durations", str(self.durations())]
        first = self.run_script(*args)
        self.assertEqual(first.returncode, 0, first.stdout + first.stderr)
        self.assertIn("test-shards: shard plan: round-robin (", first.stdout)
        recorded = self.read_durations()["plain"][self.TIMED]
        self.assertEqual(sorted(recorded),
                         ["TestFast1", "TestFast2", "TestMid", "TestSlow"])
        self.assertGreaterEqual(recorded["TestSlow"], 0.5)

        second = self.run_script(*args, "--keep-logs")
        self.assertEqual(second.returncode, 0, second.stdout + second.stderr)
        self.assertIn("test-shards: shard plan: balanced by durations "
                      f"({self.durations()})", second.stdout)
        self.assertIn("PASS 4 tests", second.stdout)
        self.assertRegex(second.stdout,
                         r"pkgtimed shard 1/2: 1 tests, exit 0, [\d.]+ s, "
                         r"planned [\d.]+ s")
        log_dir = Path(re.search(r"^logs kept: (.+)$", second.stdout,
                                 re.MULTILINE).group(1).strip())
        groups = []
        for log in sorted(log_dir.glob("*.log")):
            passed, _, _, _ = shards.parse_events(log.read_text())
            groups.append(sorted(passed))
        self.assertEqual(groups, [["TestSlow"],
                                  ["TestFast1", "TestFast2", "TestMid"]])

    def test_bad_file_is_replaced_by_a_valid_one(self):
        self.durations().parent.mkdir()
        self.durations().write_text("{broken")
        result = self.run_script("./pkgok", "--durations", str(self.durations()))
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("ignoring unreadable durations file", result.stderr)
        recorded = self.read_durations()["plain"]["example.com/shardtoy/pkgok"]
        # TestBeta is skipped: skips carry no useful duration.
        self.assertEqual(sorted(recorded), ["TestAlpha", "TestGamma",
                                            "TestHupDefault"])

    def test_failing_run_still_records(self):
        result = self.run_script("./pkgfail", "--durations", str(self.durations()))
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        recorded = self.read_durations()["plain"]["example.com/shardtoy/pkgfail"]
        self.assertEqual(sorted(recorded), ["TestBad", "TestGood"])

    def test_default_file_lives_in_the_git_common_dir(self):
        subprocess.run(["git", "init", "-q", str(self.module)], check=True,
                       capture_output=True)
        result = self.run_script("./pkgok")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        path = self.module / ".git" / "branchline-test-durations.json"
        self.assertIn("example.com/shardtoy/pkgok",
                      json.loads(path.read_text())["plain"])

    def test_no_git_dir_neither_reads_nor_writes(self):
        result = self.run_script("./pkgok")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("test-shards: shard plan: round-robin (", result.stdout)
        self.assertIn("durations are not recorded", result.stderr)
        self.assertEqual(list(Path(self.tempdir).rglob("*durations*.json")), [])

    def test_pkg_shards_flag_splits_and_one_keeps_whole(self):
        result = self.run_script("./pkgshard", "--pkg-shards", "./pkgshard=3",
                                 "--durations", str(self.durations()))
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("pkgshard shard 3/3: 2 tests", result.stdout)
        result = self.run_script("./pkgshard", "--split", "./pkgshard",
                                 "--pkg-shards", "./pkgshard=1",
                                 "--durations", str(self.durations()))
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertRegex(result.stdout,
                         r"(?m)^example\.com/shardtoy/pkgshard: 6 tests, ")
        self.assertIn("PASS 6 tests", result.stdout)


if __name__ == "__main__":
    unittest.main()
