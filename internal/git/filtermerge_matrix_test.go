package git_test

// Matrix tests of the merged filter-configuration read of passive status:
// every case computes the answer twice in the same repository — once through
// the product's StatusOpts, once through the oracle, which is the previous
// four-scope reading reimplemented literally in the test — and compares the
// neutralized filter names verbatim, while a recording executor counts the
// --worktree configuration reads the product still runs.

import (
	"context"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// filterMergeRecorder wraps an executor, counting the configuration reads by
// scope and keeping every invocation's arguments, so the neutralization the
// product computed can be read back from the -c filter entries its status
// commands carry. Unlike a command log it has no capacity to fill.
type filterMergeRecorder struct {
	real git.Executor

	mu             sync.Mutex
	configReads    int
	worktreeReads  int
	passiveNames   []string // unique filter names in first-appearance order
	passiveNameSet map[string]bool
}

func (e *filterMergeRecorder) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	e.mu.Lock()
	if len(args) > 0 && args[0] == "config" {
		e.configReads++
		for _, a := range args {
			if a == "--worktree" {
				e.worktreeReads++
			}
		}
	}
	for i, a := range args {
		if a != "-c" || i+1 >= len(args) {
			continue
		}
		if name, ok := passiveFilterEntryName(args[i+1]); ok {
			if !e.passiveNameSet[name] {
				e.passiveNameSet[name] = true
				e.passiveNames = append(e.passiveNames, name)
			}
		}
	}
	e.mu.Unlock()
	return e.real.Run(ctx, stdin, args...)
}

func (e *filterMergeRecorder) Describe() string { return e.real.Describe() }

// passiveFilterEntryName reads the filter name out of one neutralization
// assignment as passiveFilterArgs renders it: filter.<name>.clean= and
// filter.<name>.process= carry the emptied command, filter.<name>.required=false
// the dropped requirement.
func passiveFilterEntryName(kv string) (string, bool) {
	if !strings.HasPrefix(kv, "filter.") {
		return "", false
	}
	for _, suffix := range []string{".clean=", ".process=", ".required=false"} {
		if strings.HasSuffix(kv, suffix) {
			name := kv[len("filter.") : len(kv)-len(suffix)]
			if name != "" {
				return name, true
			}
		}
	}
	return "", false
}

func newFilterMergeRecorder(real git.Executor) *filterMergeRecorder {
	return &filterMergeRecorder{real: real, passiveNameSet: map[string]bool{}}
}

// snapshot returns the counters and the sorted unique neutralized names.
func (e *filterMergeRecorder) snapshot() (configReads, worktreeReads int, names []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	names = append([]string{}, e.passiveNames...)
	sort.Strings(names)
	return e.configReads, e.worktreeReads, names
}

// filterMergeOps is the matrix harness: the same cases run against a local
// repository, a loopback SSH server and a configured Linux host by feeding
// each leg's primitives.
type filterMergeOps struct {
	// initRepo creates a repository with one commit and returns its directory.
	initRepo func(t *testing.T, name string) string
	// addLinkedWorktree adds a linked worktree of the repository on a new
	// branch and returns its directory.
	addLinkedWorktree func(t *testing.T, dir, branch string) string
	// appendConfig appends text to the repository's own .git/config, for the
	// forms git config cannot write: valueless keys and exact orderings.
	appendConfig func(t *testing.T, dir, text string)
	// appendMainWorktreeConfig appends text to the main worktree's
	// .git/config.worktree directly, whatever the extension says.
	appendMainWorktreeConfig func(t *testing.T, dir, text string)
	// writeInclude writes text as a scratch configuration file and returns
	// the absolute path to include.
	writeInclude func(t *testing.T, name, text string) string
	// configWrite runs one git config write inside dir through the leg's own
	// environment, for the scoped --worktree writes git itself must place.
	configWrite func(t *testing.T, dir string, args ...string)
	// newRepo builds the repository connection the oracle reads through,
	// without the recorder.
	newRepo func(t *testing.T, dir string) *git.Repo
	// newRecordingRepo builds the connection the product is measured through.
	newRecordingRepo func(t *testing.T, dir string) (*git.Repo, *filterMergeRecorder)
}

// writeWorktreeFilter writes one filter definition into the worktree-scoped
// configuration of dir through git config --worktree, which places it into
// the worktree's own config.worktree when extensions.worktreeConfig is on.
func writeWorktreeFilter(t *testing.T, ops filterMergeOps, dir, name string) {
	t.Helper()
	ops.configWrite(t, dir, "config", "--worktree", "filter."+name+".clean", "cat")
}

// oracleFilterNames is the previous filter resolution verbatim: the filter
// values of all four scopes read one by one with the filter-only regexp, the
// worktree scope merged over the local one, and the names whose values differ
// from both inherited scopes. The error text is the first failing read's,
// in the order the reads ran.
func oracleFilterNames(repo *git.Repo) (names []string, errText string) {
	read := func(scope string) (map[string]string, error) {
		out, err := repo.Output("config", "--includes", "--null", scope, "--get-regexp", `^filter\..*\.(clean|process)$`)
		if git.ExitCode(err) == 1 {
			return nil, nil
		}
		if err != nil {
			if git.ExitCode(err) == 128 && scope == "--worktree" &&
				strings.Contains(err.Error(), "--worktree cannot be used with multiple working trees") {
				return nil, nil
			}
			return nil, err
		}
		return nullConfigValuesTest(out), nil
	}
	local, err := read("--local")
	if err != nil {
		return nil, err.Error()
	}
	worktree, err := read("--worktree")
	if err != nil {
		return nil, err.Error()
	}
	repoMap := local
	if repoMap == nil && len(worktree) > 0 {
		repoMap = map[string]string{}
	}
	for key, value := range worktree {
		repoMap[key] = value
	}
	if len(repoMap) == 0 {
		return nil, ""
	}
	global, err := read("--global")
	if err != nil {
		return nil, err.Error()
	}
	system, err := read("--system")
	if err != nil {
		return nil, err.Error()
	}
	defined := map[string]bool{}
	for key, value := range repoMap {
		name, ok := splitFilterKeyTest(key)
		if !ok {
			continue
		}
		if v, ok := global[key]; ok && v == value {
			continue
		}
		if v, ok := system[key]; ok && v == value {
			continue
		}
		defined[name] = true
	}
	names = make([]string, 0, len(defined))
	for name := range defined {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, ""
}

// nullConfigValuesTest is parseNullConfigValues copied into the test, so the
// oracle does not depend on the implementation under test.
func nullConfigValuesTest(out string) map[string]string {
	values := map[string]string{}
	for _, record := range strings.Split(out, "\x00") {
		key, value, ok := strings.Cut(record, "\n")
		if !ok || key == "" {
			continue
		}
		values[key] = value
	}
	return values
}

// splitFilterKeyTest is splitFilterKey copied into the test.
func splitFilterKeyTest(key string) (string, bool) {
	const prefix = "filter."
	if !strings.HasPrefix(key, prefix) {
		return "", false
	}
	for _, suffix := range []string{".clean", ".process"} {
		if strings.HasSuffix(key, suffix) {
			name := key[len(prefix) : len(key)-len(suffix)]
			if name != "" {
				return name, true
			}
		}
	}
	return "", false
}
