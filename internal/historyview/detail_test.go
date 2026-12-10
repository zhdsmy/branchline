package historyview

import (
	"strings"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
)

// The commit info of a commit without an author time leaves the time line
// empty: hash, author line, two consecutive empty lines, subject.
func TestCommitInfoZeroTime(t *testing.T) {
	cm := git.Commit{
		Hash:        "0123456789abcdef0123456789abcdef01234567",
		Author:      "A U Thor",
		AuthorEmail: "a@example.com",
		Subject:     "the subject",
	}
	want := strings.Join([]string{
		cm.Hash,
		"A U Thor <a@example.com>",
		"",
		"",
		"the subject",
	}, "\n")
	if got := CommitInfo(cm); got != want {
		t.Fatalf("CommitInfo without a time = %q, want %q", got, want)
	}
	cm.Date = time.Unix(1704110400, 0)
	when := time.Unix(1704110400, 0).Format("2006-01-02 15:04")
	want = strings.Join([]string{cm.Hash, "A U Thor <a@example.com>", when, "", "the subject"}, "\n")
	if got := CommitInfo(cm); got != want {
		t.Fatalf("CommitInfo with a time = %q, want %q", got, want)
	}
}
