package hosted

import (
	"github.com/zhdsmy/branchline/internal/git"
)

// Remote is one remote the Push and Create Pull Request dialog can
// target: its name, the service hosting it and the verified URL the snapshot
// read, captured so the write worker can refuse a remote changed since.
type Remote struct {
	Name    string
	Service string
	URL     string
}

// Remotes are the remotes of the snapshot whose verified URL a known
// hosting service answers, in the snapshot's order.
func Remotes(refs git.Refs, urls map[string]string) []Remote {
	var out []Remote
	for _, remote := range refs.Remotes {
		rawurl, known := urls[remote]
		if !known {
			continue
		}
		if repo, ok := Parse(rawurl); ok {
			out = append(out, Remote{Name: remote, Service: repo.Service, URL: rawurl})
		}
	}
	return out
}

// PreferredRemote is the hosted remote a web entry targets by
// default: origin when origin itself is hosted, the first hosted remote of
// the snapshot's order otherwise, and false when no remote is hosted.
func PreferredRemote(remotes []Remote) (Remote, bool) {
	if len(remotes) == 0 {
		return Remote{}, false
	}
	for _, r := range remotes {
		if r.Name == "origin" {
			return r, true
		}
	}
	return remotes[0], true
}
