package rebaseplan

import "testing"

func previewRow(hash, subject, action string) *Row {
	return &Row{Hash: hash, Subject: subject, Action: action}
}

// The preview compiles the plan rows into the commits the rebase leaves
// behind: every fold chain is one result commit — squashes and fixups folded
// in, drops gone — carrying the chain head's hash, its title or the draft's
// first line, the count of folded members and the reword/edit marks. A drop
// inside a squash chain neither ends the chain nor appears in the result.
func TestResultPreview(t *testing.T) {
	results := func(rows []*Row, drafts map[string]string) []Result {
		return Results(rows, FoldChains(rows), drafts)
	}

	t.Run("picks pass through newest first", func(t *testing.T) {
		rows := []*Row{
			previewRow("aaaaaaa1", "alpha", "Pick"),
			previewRow("bbbbbbb2", "beta", "Pick"),
		}
		got := results(rows, nil)
		if len(got) != 2 {
			t.Fatalf("results = %+v, want two entries", got)
		}
		if got[0].Hash != "bbbbbbb2" || got[1].Hash != "aaaaaaa1" {
			t.Fatalf("result order = %q, %q, want newest first", got[0].Hash, got[1].Hash)
		}
		if got[0].Short != "bbbbbbb" || got[0].Title != "beta" || got[0].Folded != 0 || got[0].Reworded || got[0].Edit {
			t.Fatalf("pick result = %+v, want the plain row", got[0])
		}
	})

	t.Run("squash and fixup fold into their head", func(t *testing.T) {
		rows := []*Row{
			previewRow("aaaaaaa1", "alpha", "Pick"),
			previewRow("bbbbbbb2", "beta", "Squash"),
			previewRow("ccccccc3", "gamma", "Fixup"),
		}
		got := results(rows, nil)
		if len(got) != 1 {
			t.Fatalf("results = %+v, want one folded commit", got)
		}
		if got[0].Hash != "aaaaaaa1" || got[0].Folded != 2 {
			t.Fatalf("fold result = %+v, want alpha's hash folding 2", got[0])
		}
	})

	t.Run("a drop inside the chain neither breaks nor appears", func(t *testing.T) {
		rows := []*Row{
			previewRow("aaaaaaa1", "alpha", "Pick"),
			previewRow("bbbbbbb2", "beta", "Squash"),
			previewRow("ccccccc3", "gamma", "Drop"),
			previewRow("ddddddd4", "delta", "Squash"),
			previewRow("eeeeeee5", "epsilon", "Pick"),
		}
		got := results(rows, nil)
		if len(got) != 2 {
			t.Fatalf("results = %+v, want two commits", got)
		}
		if got[1].Hash != "aaaaaaa1" || got[1].Folded != 2 {
			t.Fatalf("the chain folding around the drop = %+v, want alpha folding 2", got[1])
		}
		for _, r := range got {
			if r.Hash == "ccccccc3" {
				t.Fatalf("the dropped row appears in the result: %+v", got)
			}
		}
		if got[0].Hash != "eeeeeee5" {
			t.Fatalf("the pick after the chain = %+v, want epsilon first", got[0])
		}
	})

	t.Run("drops leave no trace", func(t *testing.T) {
		rows := []*Row{
			previewRow("aaaaaaa1", "alpha", "Drop"),
			previewRow("bbbbbbb2", "beta", "Pick"),
		}
		got := results(rows, nil)
		if len(got) != 1 || got[0].Hash != "bbbbbbb2" {
			t.Fatalf("results with a drop = %+v, want only beta", got)
		}
	})

	t.Run("reword and edit mark the chain head", func(t *testing.T) {
		rows := []*Row{
			previewRow("aaaaaaa1", "alpha", "Reword"),
			previewRow("bbbbbbb2", "beta", "Edit"),
			previewRow("ccccccc3", "gamma", "Pick"),
		}
		got := results(rows, nil)
		if len(got) != 3 {
			t.Fatalf("results = %+v, want three commits", got)
		}
		// Newest first: gamma at 0, beta at 1, alpha at 2.
		if !got[2].Reworded || got[2].Edit {
			t.Fatalf("reword marks = %+v, want reworded only", got[2])
		}
		if got[1].Hash != "bbbbbbb2" || !got[1].Edit || got[1].Reworded {
			t.Fatalf("edit marks = %+v, want edit only", got[1])
		}
		if got[0].Reworded || got[0].Edit {
			t.Fatalf("the plain pick = %+v, want no marks", got[0])
		}
	})

	t.Run("a draft's first line titles the result", func(t *testing.T) {
		rows := []*Row{
			previewRow("aaaaaaa1", "alpha", "Reword"),
			previewRow("bbbbbbb2", "beta", "Pick"),
		}
		drafts := map[string]string{"aaaaaaa1": "rewritten subject\n\nbody text"}
		got := results(rows, drafts)
		if len(got) != 2 || got[1].Title != "rewritten subject" {
			t.Fatalf("draft-titled result = %+v, want the draft's first line", got)
		}
		if got[0].Title != "beta" {
			t.Fatalf("the undrafted row = %+v, want its own subject", got[0])
		}
	})

	t.Run("fixup alone folds without a squash member", func(t *testing.T) {
		rows := []*Row{
			previewRow("aaaaaaa1", "alpha", "Pick"),
			previewRow("bbbbbbb2", "beta", "Fixup"),
		}
		got := results(rows, nil)
		if len(got) != 1 || got[0].Folded != 1 {
			t.Fatalf("fixup fold result = %+v, want one commit folding 1", got)
		}
	})

	t.Run("stale drafts on non-message chains never replace the subject", func(t *testing.T) {
		rows := []*Row{
			previewRow("aaaaaaa1", "alpha", "Pick"),
			previewRow("bbbbbbb2", "beta", "Fixup"),
			previewRow("ccccccc3", "gamma", "Edit"),
			previewRow("ddddddd4", "delta", "Squash"),
			previewRow("eeeeeee5", "epsilon", "Pick"),
			previewRow("fffffff6", "zeta", "Squash"),
		}
		drafts := map[string]string{
			"aaaaaaa1": "stale pick+fixup draft",
			"ccccccc3": "stale edit+squash draft",
			"eeeeeee5": "active squash draft\r\n\r\nbody",
		}
		got := results(rows, drafts)
		if len(got) != 3 {
			t.Fatalf("results = %+v, want three commits", got)
		}
		// Newest first: epsilon (active squash), gamma (edit+squash), alpha (pick+fixup).
		if got[0].Hash != "eeeeeee5" || got[0].Title != "active squash draft" {
			t.Fatalf("active squash chain = %+v, want trimmed draft title", got[0])
		}
		if got[1].Hash != "ccccccc3" || got[1].Title != "gamma" {
			t.Fatalf("edit+squash chain = %+v, want original subject gamma", got[1])
		}
		if got[2].Hash != "aaaaaaa1" || got[2].Title != "alpha" {
			t.Fatalf("pick+fixup chain = %+v, want original subject alpha", got[2])
		}
	})
}
