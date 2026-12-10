package customcmd

import (
	"errors"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// ErrStashPositionMoved is the refusal of a stash command whose reflog
// position no longer resolves to the entry the menu captured: the stash list
// moved after the menu opened, and running the values of the old entry
// against the new one would act on something the user never chose.
var ErrStashPositionMoved = errors.New("The stash list changed after the menu opened. Choose the command again.")

// VerifyStashPositionUnmoved re-reads the reflog position the values were
// captured at and refuses the run when it no longer names the same entry.
// A failed read means the position is unverifiable, which is a move the
// command must not run behind either.
func VerifyStashPositionUnmoved(repo *git.Repo, values [][2]string) error {
	stash := ""
	sha := ""
	for _, v := range values {
		switch v[0] {
		case "stash":
			stash = v[1]
		case "sha":
			sha = v[1]
		}
	}
	if stash == "" || sha == "" {
		return ErrStashPositionMoved
	}
	out, err := repo.Output("rev-parse", "--verify", stash)
	if err != nil || strings.TrimSpace(out) != sha {
		return ErrStashPositionMoved
	}
	return nil
}
