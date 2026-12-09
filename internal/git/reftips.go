package git

import "strings"

// refFormatTips prints the four fields parseRefTips reads: the full name,
// the object the reference names, the commit an annotated tag peels to
// (empty for anything else), and the target of a symbolic reference.
const refFormatTips = "%(refname)%1f%(objectname)%1f%(*objectname)%1f%(symref)"

// RefTips maps every branch, remote branch and tag to the commit it points
// at, keyed by the full reference name, with one for-each-ref. It reads the
// same tips Refs reads: a tag names the commit it peels to as Refs peels
// it, a branch names its object unpeeled, and a symbolic remote-tracking
// reference such as origin/HEAD is left out while a symbolic local branch
// is kept. It suits a check of whether the history moved, which needs no
// upstream tracking, checkout state or remotes list.
func (r *Repo) RefTips() (map[string]string, error) {
	out, err := r.run(quick, "for-each-ref", "--format="+refFormatTips, "refs/heads", "refs/remotes", "refs/tags")
	if err != nil {
		return nil, err
	}
	return parseRefTips(out), nil
}

// parseRefTips parses for-each-ref --format=refFormatTips output.
func parseRefTips(out []byte) map[string]string {
	tips := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Split(line, fieldSep)
		if len(f) < 4 {
			continue
		}
		name, hash, peeled, symref := f[0], f[1], f[2], f[3]
		switch {
		case strings.HasPrefix(name, "refs/heads/"):
		case strings.HasPrefix(name, "refs/remotes/"):
			if symref != "" {
				continue
			}
		case strings.HasPrefix(name, "refs/tags/"):
			if peeled != "" {
				hash = peeled
			}
		default:
			continue
		}
		tips[name] = hash
	}
	return tips
}
