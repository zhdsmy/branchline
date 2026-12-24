package git

import (
	"slices"
	"sort"
	"strings"
)

// passiveFilterConfig returns the -c arguments that keep a read-only
// command the app runs on its own — opening a repository, refreshing its
// state, re-reading after a write — from executing the filter programs the
// repository itself defines. A repository's .git/config is data whoever
// hands over the repository shapes: an unpacked archive or a copied
// checkout can carry filter.x.clean or filter.x.process commands, point
// files at the filter through .gitattributes, and the first status whose
// stat comparison misses the index runs them without the user asking for
// anything. Filters the repository does not define or rewrite — the user
// global and the system configuration's, such as git-lfs — still run, so
// their files keep comparing the way git would compare them. The filter of
// Git LFS counts as the repository's own once the repository names an
// extension of Git LFS, because it runs the extension's commands.
//
// The empty command assignments override the repository's values for this
// one invocation, and required=false keeps a required filter from failing
// the read once its command is gone.
func (r *Repo) passiveFilterConfig() ([]string, error) {
	names, err := r.repoDefinedFilters()
	if err != nil {
		return nil, err
	}
	return passiveFilterArgs(names), nil
}

// filterKeyPattern matches the configuration keys that decide which programs
// a status read runs: the clean and process commands of a filter, and
// everything about an extension of Git LFS. Git keeps the case of the word
// extension, and old versions of Git LFS read it in any case. The pattern is
// also part of a shell script: it holds no quote and no "!".
const filterKeyPattern = `filter\..*\.(clean|process)|lfs\.[eE][xX][tT][eE][nN][sS][iI][oO][nN]\..*`

// passiveFilterArgs renders the -c assignments neutralizing the named
// filters for one invocation: the empty command overrides the repository's
// value, and required=false keeps a required filter from failing the read
// once its command is gone.
func passiveFilterArgs(names []string) []string {
	var args []string
	for _, name := range names {
		args = append(args,
			"-c", "filter."+name+".clean=",
			"-c", "filter."+name+".process=",
			"-c", "filter."+name+".required=false",
		)
	}
	return args
}

// repoDefinedFilters lists the names of the filters whose commands the
// repository itself defines or rewrites, reading the four scopes of this
// repository. The comparison itself is filterNamesDefinedByRepo.
func (r *Repo) repoDefinedFilters() ([]string, error) {
	local, worktreeConfig, err := r.localFilterConfig()
	if err != nil {
		return nil, err
	}
	worktree := map[string]string(nil)
	if worktreeConfig {
		worktree, err = r.filterConfigValues("--worktree")
		if err != nil {
			return nil, err
		}
	}
	repo := local
	if repo == nil && len(worktree) > 0 {
		repo = map[string]string{}
	}
	for key, value := range worktree {
		repo[key] = value
	}
	if len(repo) == 0 {
		return nil, nil
	}
	global, err := r.filterConfigValues("--global")
	if err != nil {
		return nil, err
	}
	system, err := r.filterConfigValues("--system")
	if err != nil {
		return nil, err
	}
	return filterNamesDefinedByRepo(repo, global, system), nil
}

// filterNamesDefinedByRepo names the filters whose commands the repository
// itself defines or rewrites: the keys of the repository's own configuration
// whose values differ from both the global and the system value of the same
// key, or which those scopes do not set. A value equal to an inherited one
// is the user's own configuration running as it would anywhere and is left
// alone. The repository's files are the local and the worktree scopes,
// merged into repo — not the effective configuration, which would mistake
// the user's inherited keys and executor-level overrides for the
// repository's own — and every scope is read with include and includeIf
// directives resolved, so a filter hidden behind [include] is found. The
// worktree scope is read only when the repository opts into
// extensions.worktreeConfig: without the extension, the scope is another
// name for the local file — one already read — in a repository with a
// single working tree, and git refuses it with multiple working trees,
// which the reading below already answered as empty. Neither outcome can
// name a filter the local read did not, so the read is skipped then.
func filterNamesDefinedByRepo(repo, global, system map[string]string) []string {
	defined := map[string]bool{}
	for key, value := range repo {
		name, ok := splitFilterKey(key)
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
	names := make([]string, 0, len(defined))
	for name := range defined {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// splitFilterKey cuts filter.<name>.clean and filter.<name>.process into
// the filter's name. The name itself may hold dots; the cut is anchored on
// the filter. prefix and the final .clean or .process suffix. Any key of a
// Git LFS extension answers lfs, the filter that runs the extension.
func splitFilterKey(key string) (string, bool) {
	const extension = "lfs.extension."
	if len(key) > len(extension) && strings.EqualFold(key[:len(extension)], extension) {
		return "lfs", true
	}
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

// filterConfigValues reads the values of the keys filterKeyPattern matches
// in one scope — the effective configuration when no scope is given — as
// git itself resolves them, includes applied. git config exits 1 when
// nothing matches, which is an empty answer, not a failure. The worktree
// scope refuses to answer at all in a repository with several working
// trees that never opted into extensions.worktreeConfig — but that is the
// case where the scope is only another name for the local file, so the
// refusal is an empty answer too. Callers read the worktree scope only
// when the repository opted into the extension: with a single working tree
// the scope is the local file read again, and the refusal is the other
// case's empty answer, so neither outcome adds a filter.
func (r *Repo) filterConfigValues(scope ...string) (map[string]string, error) {
	args := []string{"config", "--includes", "--null"}
	args = append(args, scope...)
	args = append(args, "--get-regexp", "^("+filterKeyPattern+")$")
	out, err := r.run(quick, args...)
	if ExitCode(err) == 1 {
		return nil, nil
	}
	if err != nil {
		if ExitCode(err) == 128 &&
			slices.Contains(scope, "--worktree") &&
			strings.Contains(err.Error(), "--worktree cannot be used with multiple working trees") {
			return nil, nil
		}
		return nil, err
	}
	return parseNullConfigValues(out), nil
}

// localFilterConfig is the local scope of the repository's filter
// configuration plus whether the repository opted into
// extensions.worktreeConfig, read in one invocation: the same read lists
// the extension key beside the filter keys. The extension never enters the
// filter map. The boolean follows the safe direction: the key is opted in
// when any occurrence — wherever includes resolve it from — is not a false
// value, where the valueless form means true as git parses it. Reading the
// worktree scope once too often costs a process; missing it would hide a
// filter git itself applies.
func (r *Repo) localFilterConfig() (values map[string]string, worktreeConfig bool, err error) {
	out, err := r.run(quick, "config", "--includes", "--null", "--local", "--get-regexp", "^("+filterKeyPattern+`|extensions\.worktreeconfig)$`)
	if ExitCode(err) == 1 {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	values = map[string]string{}
	for _, record := range strings.Split(string(out), "\x00") {
		key, value, hasValue := strings.Cut(record, "\n")
		if key == "" {
			continue
		}
		if key == "extensions.worktreeconfig" {
			if !hasValue || !falseConfigValue(value) {
				worktreeConfig = true
			}
			continue
		}
		if !hasValue {
			continue
		}
		values[key] = value
	}
	if len(values) == 0 {
		values = nil
	}
	return values, worktreeConfig, nil
}

// falseConfigValue reports whether value is one of the spellings git reads
// as a false boolean: the case-insensitive false, no, off and 0, and the
// empty value.
func falseConfigValue(value string) bool {
	if value == "" {
		return true
	}
	switch strings.ToLower(value) {
	case "false", "no", "off", "0":
		return true
	}
	return false
}

// parseNullConfigValues reads git config --null output: records separated
// by NUL, each holding the key, a newline, and the value. Keys without a
// value carry no newline and do not belong to a command-valued filter.
func parseNullConfigValues(out []byte) map[string]string {
	values := map[string]string{}
	for _, record := range strings.Split(string(out), "\x00") {
		key, value, ok := strings.Cut(record, "\n")
		if !ok || key == "" {
			continue
		}
		values[key] = value
	}
	return values
}
