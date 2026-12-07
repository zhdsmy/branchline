package git_test

// The local leg of the merged filter-configuration matrix and the shared
// case runner: each case shapes a repository's own configuration, then the
// oracle — the previous four-scope reading, verbatim — and the product's
// StatusOpts answer the same question in the same repository, compared
// verbatim, with the --worktree reads counted.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// localFilterMergeOps implements the matrix harness for repositories on this
// machine.
func localFilterMergeOps() filterMergeOps {
	return filterMergeOps{
		initRepo: func(t *testing.T, name string) string {
			t.Helper()
			dir, _ := initCommittedLocal(t, name)
			return dir
		},
		addLinkedWorktree: func(t *testing.T, dir, branch string) string {
			t.Helper()
			linked := filepath.Join(t.TempDir(), "linked")
			localGit(t, dir, "worktree", "add", "-q", "-b", branch, linked)
			return linked
		},
		appendConfig: func(t *testing.T, dir, text string) {
			t.Helper()
			cfg := filepath.Join(dir, ".git", "config")
			old, err := os.ReadFile(cfg)
			if err != nil {
				t.Fatalf("read .git/config: %v", err)
			}
			if err := os.WriteFile(cfg, append(old, []byte(text)...), 0o644); err != nil {
				t.Fatalf("write .git/config: %v", err)
			}
		},
		appendMainWorktreeConfig: func(t *testing.T, dir, text string) {
			t.Helper()
			cfg := filepath.Join(dir, ".git", "config.worktree")
			old, err := os.ReadFile(cfg)
			if err != nil && !os.IsNotExist(err) {
				t.Fatalf("read .git/config.worktree: %v", err)
			}
			if err := os.WriteFile(cfg, append(old, []byte(text)...), 0o644); err != nil {
				t.Fatalf("write .git/config.worktree: %v", err)
			}
		},
		writeInclude: func(t *testing.T, name, text string) string {
			t.Helper()
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatalf("write include file: %v", err)
			}
			return path
		},
		configWrite: func(t *testing.T, dir string, args ...string) {
			t.Helper()
			localGit(t, dir, args...)
		},
		newRepo: func(t *testing.T, dir string) *git.Repo {
			t.Helper()
			return git.New(&git.LocalExecutor{Dir: dir})
		},
		newRecordingRepo: func(t *testing.T, dir string) (*git.Repo, *filterMergeRecorder) {
			t.Helper()
			ex := &git.LocalExecutor{Dir: dir}
			rec := newFilterMergeRecorder(ex)
			return git.New(rec), rec
		},
	}
}

// assertFilterMerge answers the neutralization question both ways in dir and
// compares verbatim: the oracle's names and error text — or the wrapped
// error text StatusOpts reports — against the names the product's invocations
// carry and its own error. wantWorktreeReads is the exact number of --worktree
// configuration reads the product may still run. expectFilters says the
// oracle must have found at least one filter, so a broken fixture cannot pass
// vacuously as an empty answer on both sides.
func assertFilterMerge(t *testing.T, ops filterMergeOps, dir string, expectFilters bool, wantWorktreeReads int) {
	t.Helper()

	oracleNames, oracleErr := oracleFilterNames(ops.newRepo(t, dir))

	repo, rec := ops.newRecordingRepo(t, dir)
	_, statusErr := repo.StatusOpts(false)
	_, worktreeReads, productNames := rec.snapshot()

	if oracleErr != "" {
		if statusErr == nil {
			t.Fatalf("oracle errors with %q but the product status read succeeded with names %v", oracleErr, productNames)
		}
		wantErr := "read repository filter configuration: " + oracleErr
		if statusErr.Error() != wantErr {
			t.Fatalf("product error = %q, want verbatim %q", statusErr.Error(), wantErr)
		}
	} else {
		if statusErr != nil {
			t.Fatalf("oracle is clean but the product status read failed: %v", statusErr)
		}
		if len(productNames) != len(oracleNames) {
			t.Fatalf("product neutralized %v, oracle computed %v", productNames, oracleNames)
		}
		for i := range oracleNames {
			if productNames[i] != oracleNames[i] {
				t.Fatalf("product neutralized %v, oracle computed %v", productNames, oracleNames)
			}
		}
		if expectFilters && len(oracleNames) == 0 {
			t.Fatal("the fixture is broken: the oracle found no filter where the case defines one")
		}
	}
	if worktreeReads != wantWorktreeReads {
		t.Fatalf("--worktree configuration reads = %d, want %d", worktreeReads, wantWorktreeReads)
	}
}

// runFilterMergeMatrix runs every case of the merged-read matrix against one
// leg's primitives.
func runFilterMergeMatrix(t *testing.T, ops filterMergeOps) {
	t.Helper()

	t.Run("NoFilters", func(t *testing.T) {
		dir := ops.initRepo(t, "fm-none")
		assertFilterMerge(t, ops, dir, false, 0)
	})

	t.Run("LocalFilterSingleWorktree", func(t *testing.T) {
		dir := ops.initRepo(t, "fm-local")
		ops.appendConfig(t, dir, "[filter \"x\"]\n\tclean = cat\n")
		assertFilterMerge(t, ops, dir, true, 0)
	})

	t.Run("MultiWorktreeNoExtension", func(t *testing.T) {
		runFilterMergeMultiWorktreeNoExtension(t, ops)
	})

	t.Run("LinkedWorktreeFilterFound", func(t *testing.T) {
		runFilterMergeLinkedWorktreeFilterFound(t, ops)
	})

	t.Run("TruthyValues", func(t *testing.T) {
		for _, value := range []string{"yes", "on", "1", "TRUE"} {
			t.Run(value, func(t *testing.T) {
				dir := ops.initRepo(t, "fm-truthy")
				ops.appendConfig(t, dir, "[extensions]\n\tworktreeConfig = "+value+"\n")
				ops.appendMainWorktreeConfig(t, dir, "[filter \"wtv\"]\n\tclean = cat\n")
				assertFilterMerge(t, ops, dir, true, 1)
			})
		}
	})

	// The valueless form — the key written without '=' — means true; only a
	// direct write of the configuration file produces it.
	t.Run("ValuelessExtension", func(t *testing.T) {
		dir := ops.initRepo(t, "fm-valueless")
		ops.appendConfig(t, dir, "[extensions]\n\tworktreeConfig\n")
		ops.appendMainWorktreeConfig(t, dir, "[filter \"wtv\"]\n\tclean = cat\n")
		assertFilterMerge(t, ops, dir, true, 1)
	})

	// Every false value skips the worktree read; the filter planted in
	// config.worktree stays dormant exactly as git itself leaves it, and
	// neither implementation ever finds it.
	t.Run("FalsyValues", func(t *testing.T) {
		cases := []struct {
			name string
			line string
		}{
			{"false", "worktreeConfig = false"},
			{"no", "worktreeConfig = no"},
			{"off", "worktreeConfig = off"},
			{"zero", "worktreeConfig = 0"},
			{"empty", "worktreeConfig ="},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dir := ops.initRepo(t, "fm-falsy")
				ops.appendConfig(t, dir, "[extensions]\n\t"+tc.line+"\n")
				ops.appendMainWorktreeConfig(t, dir, "[filter \"dormant\"]\n\tclean = cat\n")
				assertFilterMerge(t, ops, dir, false, 0)
			})
		}
	})

	// The extension reaching the local file only through an include still
	// counts as opted in: reading one scope too many is cheap, missing a
	// worktree-scoped filter on a git that honors the include is not.
	t.Run("IncludeOnlyExtension", func(t *testing.T) {
		dir := ops.initRepo(t, "fm-include")
		inc := ops.writeInclude(t, "fm-ext.inc", "[extensions]\n\tworktreeConfig = true\n")
		ops.appendConfig(t, dir, "[filter \"lcf\"]\n\tclean = cat\n[include]\n\tpath = "+inc+"\n")
		assertFilterMerge(t, ops, dir, true, 1)
	})

	// The local file says false and the include says true afterwards: one
	// non-false occurrence is enough to keep the worktree read.
	t.Run("LocalFalseIncludeTrue", func(t *testing.T) {
		dir := ops.initRepo(t, "fm-false-include")
		inc := ops.writeInclude(t, "fm-ext2.inc", "[extensions]\n\tworktreeConfig = true\n")
		ops.appendConfig(t, dir, "[extensions]\n\tworktreeConfig = false\n[filter \"lcf\"]\n\tclean = cat\n[include]\n\tpath = "+inc+"\n")
		assertFilterMerge(t, ops, dir, true, 1)
	})

	// A value git cannot parse as a boolean fails every read of the
	// repository's configuration, before and after the merge: both sides
	// report the identical failure.
	t.Run("UnparseableExtensionErrors", func(t *testing.T) {
		runFilterMergeUnparseableExtensionErrors(t, ops)
	})
}

func runFilterMergeMultiWorktreeNoExtension(t *testing.T, ops filterMergeOps) {
	t.Helper()
	dir := ops.initRepo(t, "fm-multi")
	ops.appendConfig(t, dir, "[filter \"x\"]\n\tclean = cat\n")
	ops.addLinkedWorktree(t, dir, "fm-multi-side")
	assertFilterMerge(t, ops, dir, true, 0)
}

func runFilterMergeLinkedWorktreeFilterFound(t *testing.T, ops filterMergeOps) {
	t.Helper()
	dir := ops.initRepo(t, "fm-linked")
	ops.appendConfig(t, dir, "[extensions]\n\tworktreeConfig = true\n")
	linked := ops.addLinkedWorktree(t, dir, "fm-linked-side")
	// The filter lives only in the linked worktree's config.worktree; the
	// write goes through git itself because extensions.worktreeConfig is on.
	writeWorktreeFilter(t, ops, linked, "wt")
	assertFilterMerge(t, ops, linked, true, 1)
}

func runFilterMergeUnparseableExtensionErrors(t *testing.T, ops filterMergeOps) {
	t.Helper()
	dir := ops.initRepo(t, "fm-maybe")
	ops.appendConfig(t, dir, "[extensions]\n\tworktreeConfig = maybe\n")
	assertFilterMerge(t, ops, dir, false, 0)
}

// TestFilterMergeMatrixLocal runs the merged filter-configuration matrix
// against repositories on this machine.
func TestFilterMergeMatrixLocal(t *testing.T) {
	runFilterMergeMatrix(t, localFilterMergeOps())
}

// A plain repository without filters costs exactly one configuration read
// per status: the merged local read. The second, worktree-scoped read only
// ever ran when the repository opted into extensions.worktreeConfig, so a
// repository that did not must not pay it.
func TestStatusConfigReadCount(t *testing.T) {
	dir, _ := initCommittedLocal(t, "fm-count")
	repo, rec := localFilterMergeOps().newRecordingRepo(t, dir)
	if _, err := repo.StatusOpts(false); err != nil {
		t.Fatalf("status read: %v", err)
	}
	configReads, worktreeReads, _ := rec.snapshot()
	if configReads != 1 {
		t.Fatalf("configuration reads of one plain status = %d, want 1", configReads)
	}
	if worktreeReads != 0 {
		t.Fatalf("--worktree configuration reads of one plain status = %d, want 0", worktreeReads)
	}
}
