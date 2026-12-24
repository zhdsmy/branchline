package git

// Batch reading of submodule states: one fixed set of git invocations per
// batch of up to fifty paths instead of four to five per submodule. Over
// SSH every invocation is a round trip, so a repository with fifty
// submodules drops from over two hundred round trips to three.
//
// The protocol answers everything through NUL-terminated fields, never
// lines: paths and configuration values hold newlines without confusing the
// framing. Three invocations read one batch:
//
//  1. ls-files -s -z -- <all paths> answers the gitlinks the index records
//     for them, in one command whatever their number.
//  2. probeSubmoduleStatesScript answers, per path, whether the path is its
//     own repository's top level, its HEAD, and its configuration's filter
//     entries — everything the batch needs to know before it can read
//     further, because the filters decide how the status of step 3 must be
//     invoked. The same script appends the global and system scopes' filter
//     entries once, so the comparison against the submodule's own keys
//     costs no extra round trip. Binary-frail output — the NUL-framed
//     configuration values — travels base64-encoded, since shell variables
//     cannot carry NUL bytes.
//  3. submoduleStatesScript runs the rev-list counts and the status of
//     every checked-out submodule, each status with the -c assignments that
//     neutralize the filters the submodule itself defines or rewrites —
//     the same comparison passiveFilterConfig makes for the parent, per
//     submodule, against the values step 2 already answered.
//
// The scripts keep shell history expansion out of their text — no "!" — for
// the login shells that expand it even in scripts.

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// submoduleStateBatchSize bounds one batch: the scripts carry every path
// and the status captures can grow large, so the work splits into pieces an
// invocation comfortably holds.
const submoduleStateBatchSize = 50

// SubmoduleStateResult is one path's answer of a batch read: the state as
// SubmoduleStateOf would have read it, or the error that read would have
// returned. The state is the partial one of the failure, exactly as the
// single-path read reports it.
type SubmoduleStateResult struct {
	State SubmoduleState
	Err   error
}

// SubmoduleStates reads the states of the submodules at paths in one fixed
// set of git invocations per batch of fifty, independent of how many paths
// a batch holds. Every path answers its own result: one submodule that does
// not read fails only its own entry. The returned error is for the batch
// itself — a failed ls-files, a script that never answered, a truncated
// stream — and no states are reliable then. An empty input runs nothing and
// answers nothing. The order of the results is the order of the input.
func (r *Repo) SubmoduleStates(paths []string) ([]SubmoduleStateResult, error) {
	var out []SubmoduleStateResult
	for start := 0; start < len(paths); start += submoduleStateBatchSize {
		batch := paths[start:min(start+submoduleStateBatchSize, len(paths))]
		res, err := r.submoduleStatesBatch(batch)
		if err != nil {
			return nil, err
		}
		out = append(out, res...)
	}
	return out, nil
}

// submoduleProbe is what one path's probe record answered: the top level of
// the repository the path sits in and its HEAD — empty when either failed
// to resolve — and the raw NUL-framed filter configuration entries of the
// local and worktree scopes, or their read's failure.
type submoduleProbe struct {
	top      string
	head     string
	localRaw string
	localErr bool
	wtRaw    string
	wtErr    bool
}

// submoduleStatesBatch reads one batch of at most submoduleStateBatchSize
// paths through the three invocations described above.
func (r *Repo) submoduleStatesBatch(batch []string) ([]SubmoduleStateResult, error) {
	results := make([]SubmoduleStateResult, len(batch))
	for i, p := range batch {
		results[i].State.Path = p
	}

	recorded, err := r.lsFilesGitlinks(batch)
	if err != nil {
		return nil, err
	}
	trimmed := make([]string, len(batch))
	for i, p := range batch {
		trimmed[i] = strings.Trim(p, "/")
		if sha, ok := recorded[p]; ok {
			results[i].State.Recorded = sha
		} else {
			results[i].State.Recorded = recorded[trimmed[i]]
		}
	}

	probeOut, err := r.Script(probeSubmoduleStatesScript(batch))
	if err != nil {
		return nil, err
	}
	probes, scopes, err := parseSubmoduleProbeOutput([]byte(probeOut), len(batch))
	if err != nil {
		return nil, err
	}

	// The probe decides which paths have a working tree of their own at
	// all: only those read further, exactly as the single-path read decides.
	checkedOut := make([]bool, len(batch))
	for i, probe := range probes {
		if probe.head == "" {
			continue
		}
		if !strings.HasSuffix(strings.TrimSpace(probe.top), "/"+trimmed[i]) {
			continue
		}
		checkedOut[i] = true
		results[i].State.Head = probe.head
	}

	// The per-path filter neutralizations: the submodule's own local and
	// worktree entries compared with the global and system ones. A probe
	// whose configuration failed to read fails its path's status — a read
	// that cannot neutralize what it cannot see never runs — exactly as the
	// single-path read reports the error instead of the state. The inherited
	// scopes read only when a submodule defines anything, and their failure
	// fails only such a path, as the single-path read never asks for them
	// otherwise.
	global := parseNullConfigValues([]byte(scopes.global))
	system := parseNullConfigValues([]byte(scopes.system))
	overrides := make([][]string, len(batch))
	for i := range batch {
		if !checkedOut[i] {
			continue
		}
		if probes[i].localErr || probes[i].wtErr {
			results[i].Err = fmt.Errorf("reading the filter configuration of submodule %s failed, so its status never ran", batch[i])
			continue
		}
		repo := parseNullConfigValues([]byte(probes[i].localRaw))
		for key, value := range parseNullConfigValues([]byte(probes[i].wtRaw)) {
			repo[key] = value
		}
		if len(repo) == 0 {
			continue
		}
		if scopes.globalErr || scopes.systemErr {
			results[i].Err = fmt.Errorf("reading the inherited filter configuration failed, so the status of submodule %s never ran", batch[i])
			continue
		}
		overrides[i] = passiveFilterArgs(filterNamesDefinedByRepo(repo, global, system))
	}

	stateOut, err := r.Script(submoduleStatesScript(batch, results, overrides))
	if err != nil {
		return nil, err
	}
	states, err := parseSubmoduleStateOutput([]byte(stateOut), len(batch))
	if err != nil {
		return nil, err
	}
	for i, st := range states {
		if !checkedOut[i] || results[i].Err != nil {
			continue
		}
		if len(st.revList) > 0 {
			f := strings.Fields(st.revList)
			if len(f) == 2 {
				results[i].State.Behind, _ = strconv.Atoi(f[0])
				results[i].State.Ahead, _ = strconv.Atoi(f[1])
			}
		}
		if st.statusErr {
			results[i].Err = fmt.Errorf("git status of submodule %s failed, so its changes do not count", batch[i])
			continue
		}
		changes := ParseStatus([]byte(st.status))
		if len(overrides[i]) > 0 {
			r.dropUntouched(&changes, []byte(st.status), "-C", batch[i])
		}
		files := map[string]bool{}
		for _, f := range slices.Concat(changes.Staged, changes.Unstaged) {
			files[f.Path] = true
		}
		results[i].State.Uncommitted = len(files)
	}
	return results, nil
}

// lsFilesGitlinks answers the commit the index records for every path of
// the batch that is a gitlink, read in one command. Entries of a conflicted
// gitlink share the path: the first of them answers, exactly as the
// single-path read treats the first 160000 line.
func (r *Repo) lsFilesGitlinks(batch []string) (map[string]string, error) {
	args := []string{"ls-files", "-s", "-z", "--"}
	args = append(args, batch...)
	out, err := r.run(quick, args...)
	if err != nil {
		return nil, err
	}
	recorded := map[string]string{}
	for _, entry := range strings.Split(string(out), "\x00") {
		if entry == "" {
			continue
		}
		meta, path, ok := strings.Cut(entry, "\t")
		if !ok {
			continue
		}
		f := strings.Fields(meta)
		if len(f) >= 2 && f[0] == "160000" {
			if _, seen := recorded[path]; !seen {
				recorded[path] = f[1]
			}
		}
	}
	return recorded, nil
}

// probeSubmoduleStatesScript is the POSIX sh program answering the probe
// records of one batch. The cd prologue puts the script at the repository's
// top level — the directory git runs shell aliases in — so the relative
// paths of .gitmodules resolve exactly where the index means them, whatever
// directory the repository was opened at. Every path and argument is shell
// quoted in Go, and the script holds no "!" for the login shells that
// expand history even in scripts.
//
// Per path the record is four NUL-terminated fields in order: the top level
// the path's own repository reports, its HEAD, then the local and worktree
// scopes' filter configuration entries base64-encoded — a failed read
// answers the field .ERR instead. One field each for the global and the
// system scope closes the output. Every field prints even when the command
// behind it failed, so the fields never fall out of step with the input.
func probeSubmoduleStatesScript(paths []string) string {
	var b strings.Builder
	b.WriteString(`top=$(git rev-parse --show-toplevel) || exit 1; CDPATH=; cd -P "$top" 2>/dev/null || cd "$top" || exit 1; `)
	b.WriteString(`d=$(mktemp -d "${TMPDIR:-/tmp}/branchline-substate.XXXXXX") || exit 1; trap 'rm -rf "$d"' EXIT INT TERM HUP; `)
	// probe_cfg <dir> <scope> answers the scope's filter entries of the
	// repository at dir, base64-encoded: git config's NUL-framed output
	// cannot pass through a shell variable, so the capture goes to a file
	// and the encoding reads the file. Exit 1 is an empty answer, exactly
	// as the direct read treats it, and the worktree scope's refusal in a
	// multi-worktree repository without extensions.worktreeConfig is one
	// too — there the scope is only another name for the local file.
	b.WriteString(`probe_cfg() { if git -C "$1" config --includes --null "$2" --get-regexp '^(` + filterKeyPattern + `)$' > "$d/out" 2> "$d/err"; then base64 < "$d/out" | tr -d '\r\n'; else rc=$?; if [ "$rc" -eq 1 ]; then base64 < "$d/out" | tr -d '\r\n'; elif [ "$rc" -eq 128 ] && [ "$2" = "--worktree" ] && grep -q -F -e '--worktree cannot be used with multiple working trees' "$d/err"; then :; else printf '%s' '.ERR'; fi; fi; }; `)
	for _, p := range paths {
		q := ShellQuote(p)
		// The top level and HEAD of the path's own repository: a directory
		// that is no repository of its own answers empty fields for both —
		// its top level is the parent's then — an unborn HEAD only for
		// HEAD. The captures are single-line values, safe for command
		// substitution.
		fmt.Fprintf(&b, `{ tl=$(git -C %s rev-parse --show-toplevel 2>/dev/null) || tl=''; printf '%%s\000' "$tl"; }; `, q)
		fmt.Fprintf(&b, `{ hd=$(git -C %s rev-parse --verify -q HEAD 2>/dev/null) || hd=''; printf '%%s\000' "$hd"; }; `, q)
		fmt.Fprintf(&b, `{ printf '%%s\000' "$(probe_cfg %s --local)"; printf '%%s\000' "$(probe_cfg %s --worktree)"; }; `, q, q)
	}
	// The global and system scopes once per batch, read where the repository
	// is: over SSH they are the server account's files, exactly what the
	// submodule's values compare against there.
	b.WriteString(`printf '%s\000' "$(probe_cfg . --global)"; printf '%s\000' "$(probe_cfg . --system)"; `)
	b.WriteString("exit 0")
	return b.String()
}

// submoduleStatesScript is the POSIX sh program answering the state records
// of one batch, three NUL-terminated fields per input path in order: the
// rev-list counts raw — empty when the comparison does not run or fails,
// counting as zero exactly as the single-path read treats a failed rev-list
// — the status output base64-encoded, and the status failure marker, empty
// on success. Paths without a working tree of their own, or whose filter
// configuration failed to read, answer empty fields: their error is already
// decided, and nothing runs for them. The status of every other path runs
// with the -c assignments neutralizing the filters the submodule itself
// defines or rewrites, with the fsmonitor of the submodule's own
// configuration off, and with --ignore-submodules=dirty so nested
// submodules' own configurations never execute filters either.
func submoduleStatesScript(paths []string, results []SubmoduleStateResult, overrides [][]string) string {
	var b strings.Builder
	b.WriteString(`top=$(git rev-parse --show-toplevel) || exit 1; CDPATH=; cd -P "$top" 2>/dev/null || cd "$top" || exit 1; `)
	b.WriteString(`d=$(mktemp -d "${TMPDIR:-/tmp}/branchline-substate.XXXXXX") || exit 1; trap 'rm -rf "$d"' EXIT INT TERM HUP; `)
	for i, p := range paths {
		res := results[i]
		if res.State.Head == "" || res.Err != nil {
			b.WriteString(`printf '\000\000\000'; `)
			continue
		}
		q := ShellQuote(p)
		if res.State.Recorded != "" && res.State.Recorded != res.State.Head {
			fmt.Fprintf(&b, `{ rl=$(git -C %s rev-list --left-right --count %s 2>/dev/null) || rl=''; printf '%%s\000' "$rl"; }; `,
				q, ShellQuote(res.State.Recorded+"...HEAD"))
		} else {
			b.WriteString(`printf '\000'; `)
		}
		var args strings.Builder
		for _, a := range overrides[i] {
			args.WriteString(" " + ShellQuote(a))
		}
		// The status runs once: its exit decides the failure marker, its
		// output encodes from the file the redirect captured. A failed
		// status still answers both fields, empty output and the marker.
		// --ignore-submodules=dirty keeps status from descending into any
		// nested submodule's working tree where nested local filters live;
		// a nested submodule whose gitlink commit moved still shows.
		fmt.Fprintf(&b, `{ if git -C %s -c core.fsmonitor=false%s status --porcelain=v2 -z --untracked-files=normal --ignore-submodules=dirty > "$d/out" 2>/dev/null; then sf=''; else sf='x'; fi; base64 < "$d/out" | tr -d '\r\n'; printf '\000'; printf '%%s\000' "$sf"; }; `,
			q, args.String())
	}
	b.WriteString("exit 0")
	return b.String()
}

// probeScopes is what the probe script answered for the two inherited
// scopes, base64-decoded, or their read's failure.
type probeScopes struct {
	global    string
	globalErr bool
	system    string
	systemErr bool
}

// parseSubmoduleProbeOutput reads the probe script's answer: four
// NUL-terminated fields per input path, then one for the global scope and
// one for the system scope. An answer whose field count disagrees, or whose
// stream ends unterminated, is a truncated answer and fails the batch —
// never a guess at a shifted record.
func parseSubmoduleProbeOutput(out []byte, count int) ([]submoduleProbe, probeScopes, error) {
	const fieldsPerPath = 4
	want := count*fieldsPerPath + 2
	fields, err := nulTerminatedFields(out, want, "the submodule probe")
	if err != nil {
		return nil, probeScopes{}, err
	}
	decode := func(field string) (string, error) {
		if field == "" {
			return "", nil
		}
		raw, err := base64.StdEncoding.DecodeString(field)
		if err != nil {
			return "", err
		}
		return string(raw), nil
	}
	probes := make([]submoduleProbe, count)
	for i := 0; i < count; i++ {
		base := i * fieldsPerPath
		probes[i] = submoduleProbe{
			top:      fields[base],
			head:     fields[base+1],
			localErr: fields[base+2] == ".ERR",
			wtErr:    fields[base+3] == ".ERR",
		}
		for _, scope := range []struct {
			raw  string
			err  bool
			name string
			dst  *string
		}{
			{fields[base+2], probes[i].localErr, "local", &probes[i].localRaw},
			{fields[base+3], probes[i].wtErr, "worktree", &probes[i].wtRaw},
		} {
			if scope.err {
				continue
			}
			decoded, err := decode(scope.raw)
			if err != nil {
				return nil, probeScopes{}, fmt.Errorf("the submodule probe answered a corrupt %s scope", scope.name)
			}
			*scope.dst = decoded
		}
	}
	var scopes probeScopes
	scopes.globalErr = fields[len(fields)-2] == ".ERR"
	scopes.systemErr = fields[len(fields)-1] == ".ERR"
	if !scopes.globalErr {
		decoded, err := decode(fields[len(fields)-2])
		if err != nil {
			return nil, probeScopes{}, fmt.Errorf("the submodule probe answered a corrupt global scope")
		}
		scopes.global = decoded
	}
	if !scopes.systemErr {
		decoded, err := decode(fields[len(fields)-1])
		if err != nil {
			return nil, probeScopes{}, fmt.Errorf("the submodule probe answered a corrupt system scope")
		}
		scopes.system = decoded
	}
	return probes, scopes, nil
}

// submoduleStateFields is one path's state record: the raw rev-list answer,
// the decoded status output, and whether the status failed.
type submoduleStateFields struct {
	revList   string
	status    string
	statusErr bool
}

// parseSubmoduleStateOutput reads the state script's answer: three
// NUL-terminated fields per input path. An answer whose field count
// disagrees, or whose stream ends unterminated, is a truncated answer and
// fails the batch.
func parseSubmoduleStateOutput(out []byte, count int) ([]submoduleStateFields, error) {
	want := count * 3
	fields, err := nulTerminatedFields(out, want, "the submodule state read")
	if err != nil {
		return nil, err
	}
	states := make([]submoduleStateFields, count)
	for i := 0; i < count; i++ {
		base := i * 3
		states[i].revList = fields[base]
		encoded := fields[base+1]
		if encoded != "" {
			raw, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				return nil, fmt.Errorf("the submodule state read answered corrupt output")
			}
			states[i].status = string(raw)
		}
		states[i].statusErr = fields[base+2] != ""
	}
	return states, nil
}

// nulTerminatedFields splits a NUL-terminated stream into exactly want
// fields: the stream must end with its terminator, and neither a field
// short nor a byte extra is ever an answer.
func nulTerminatedFields(out []byte, want int, what string) ([]string, error) {
	if len(out) == 0 || out[len(out)-1] != 0 {
		return nil, fmt.Errorf("%s answered a truncated stream", what)
	}
	parts := strings.Split(string(out[:len(out)-1]), "\x00")
	if len(parts) != want {
		return nil, fmt.Errorf("%s answered %d fields instead of %d, a truncated stream", what, len(parts), want)
	}
	return parts, nil
}
