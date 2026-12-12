package git

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// StagedFileSize is one staged file over the warning threshold: its
// repository-relative path and the byte count of the blob the commit would
// write for it.
type StagedFileSize struct {
	Path string
	Size int64
}

// StagedLargeFiles lists the files the index would commit whose new blob is
// larger than threshold bytes, sorted by path. The scan is one cached raw
// diff — never written with HEAD, so a repository without its first commit
// answers the same — whose entries are the candidates: additions,
// modifications and typechanges of regular files, and renames or copies
// whose blob changed. A pure rename or copy is never a candidate because
// the blob the commit would hold is the one the history already carries,
// and a gitlink is no blob of this repository. The sizes come from a single
// cat-file batch fed with the candidates' new blobs — skipped entirely
// without candidates — and only blobs strictly over the threshold list. A
// file already tracked by Git LFS never appears in the result, because its
// staged content is the hundred-byte pointer, not the payload.
func (r *Repo) StagedLargeFiles(threshold int64) ([]StagedFileSize, error) {
	files, _, err := r.ScanStagedFiles(threshold)
	return files, err
}

// ScanStagedFiles binds a warning to the same raw diff used to size blobs.
func (r *Repo) ScanStagedFiles(threshold int64) ([]StagedFileSize, [32]byte, error) {
	out, err := r.run(quick, "diff", "--cached", "--raw", "-z", "-M", "--no-abbrev")
	if err != nil {
		return nil, [32]byte{}, err
	}
	files, err := r.largeFilesInDiff(out, threshold)
	return files, sha256.Sum256(out), err
}

func (r *Repo) largeFilesInDiff(out []byte, threshold int64) ([]StagedFileSize, error) {
	type candidate struct {
		path string
		sha  string
	}
	var candidates []candidate
	seen := map[string]bool{}
	var input strings.Builder
	for _, entry := range parseRawZEntries(out) {
		if entry.status == 'D' || entry.newMode == "160000" {
			// A gitlink is the submodule's commit id, not a blob: staging one
			// moves no large content into this repository.
			continue
		}
		if entry.newSHA == "" || entry.newSHA == entry.oldSHA {
			continue
		}
		path := entry.paths[len(entry.paths)-1]
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		candidates = append(candidates, candidate{path: path, sha: entry.newSHA})
		input.WriteString(entry.newSHA)
		input.WriteByte('\n')
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	sizes, err := r.runInput(quick, []byte(input.String()), "cat-file", "--batch-check=%(objectname) %(objectsize)")
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimRight(string(sizes), "\n"), "\n")
	var large []StagedFileSize
	for i, cand := range candidates {
		if i >= len(lines) {
			break
		}
		fields := strings.Fields(lines[i])
		if len(fields) < 2 {
			// An unparsable answer — "missing" for a blob the index lost
			// mid-scan — is no measurement: the file cannot be judged, so
			// the scan reports nothing for it rather than refusing the
			// commit over a race.
			continue
		}
		size, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		if size > threshold {
			large = append(large, StagedFileSize{Path: cand.path, Size: size})
		}
	}
	sort.Slice(large, func(i, j int) bool { return large[i].Path < large[j].Path })
	return large, nil
}

// rawZEntry is one entry of a NUL-separated raw diff: the modes and object
// ids of both sides, the status letter, and the paths the entry carries —
// one for plain entries, source and destination for a rename or copy.
type rawZEntry struct {
	oldMode, newMode string
	oldSHA, newSHA   string
	status           byte
	paths            []string
}

// parseRawZEntries parses the output of git diff --raw -z: every entry is a
// header token holding the modes, object ids and status, followed by one
// path — or, for a rename or copy, the source path and then the
// destination. Malformed fragments count nothing.
func parseRawZEntries(out []byte) []rawZEntry {
	tokens := strings.Split(string(out), "\x00")
	pos := 0
	var entries []rawZEntry
	for pos < len(tokens) {
		header := tokens[pos]
		pos++
		if !strings.HasPrefix(header, ":") {
			continue
		}
		fields := strings.Fields(header[1:])
		if len(fields) < 5 {
			continue
		}
		status := fields[4]
		if status == "" {
			continue
		}
		entry := rawZEntry{
			oldMode: fields[0],
			newMode: fields[1],
			oldSHA:  fields[2],
			newSHA:  fields[3],
			status:  status[0],
		}
		count := 1
		if entry.status == 'R' || entry.status == 'C' {
			count = 2
		}
		if pos+count > len(tokens) {
			break
		}
		entry.paths = tokens[pos : pos+count]
		pos += count
		entries = append(entries, entry)
	}
	return entries
}

// LFSTrackFiles records every path in .gitattributes with git lfs track
// --filename — the argument is a file name, so a character git would read
// as a wildcard in a pattern is written escaped — stages that file, and
// renormalizes the staged copies of exactly those paths: the clean filter
// of the new pattern replaces each staged payload with its LFS pointer,
// leaving the commit for the user to make. An empty list is refused before
// git-lfs runs.
func (r *Repo) LFSTrackFiles(paths []string) error {
	if len(paths) == 0 {
		return fmt.Errorf("tracking files with Git LFS needs at least one path")
	}
	if err := r.runPathBatches([]string{"lfs", "track", "--filename", "--"}, paths); err != nil {
		return err
	}
	if err := r.Stage(".gitattributes"); err != nil {
		return err
	}
	return r.runPathBatches([]string{"add", "--renormalize", "--"}, paths)
}
