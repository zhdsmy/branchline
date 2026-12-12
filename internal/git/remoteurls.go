package git

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

// PushTargetID covers the entire ordered set of expanded push URLs.
// Only a digest crosses into the snapshot and the confirmation dialog.
func (r *Repo) PushTargetID(remote string) ([32]byte, error) {
	out, err := r.run(quick, "remote", "get-url", "--push", "--all", "--", remote)
	if err != nil || len(out) == 0 {
		return [32]byte{}, fmt.Errorf("cannot verify the push destination for %s", remote)
	}
	return sha256.Sum256(out), nil
}

// RemoteURLs reads the fetch URLs, including url.insteadOf expansion as
// remote get-url does. It is intended for background repository refresh,
// so opening a menu never waits for git or for an SSH connection.
func (r *Repo) RemoteURLs() (map[string]string, error) {
	names, err := r.run(quick, "remote")
	if err != nil {
		return nil, err
	}
	urls := map[string]string{}
	for _, name := range strings.Split(strings.TrimSpace(string(names)), "\n") {
		if name == "" {
			continue
		}
		url, err := r.RemoteURL(name)
		if err != nil {
			return urls, err
		}
		urls[name] = url
	}
	return urls, nil
}
