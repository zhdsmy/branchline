package git

// SubmoduleState is where a checked out submodule stands against the
// commit the repository records for it: the commits it is behind and ahead
// by, and its uncommitted changes.
type SubmoduleState struct {
	Path string
	// Recorded is the commit the index of the repository holds for it.
	Recorded string
	// Head is the commit the submodule has checked out; empty when the
	// submodule is not checked out.
	Head string
	// Behind counts the commits of Recorded that Head lacks, Ahead those of
	// Head that Recorded lacks.
	Behind, Ahead int
	// Uncommitted counts the files of the submodule with changes of their
	// own, tracked or not.
	Uncommitted int
}

// CheckedOut reports whether the submodule has a working tree here.
func (s SubmoduleState) CheckedOut() bool { return s.Head != "" }

// SubmoduleStateOf reads the state of the submodule at path. Everything
// runs through git of the repository, so it is the same for a repository on
// this machine and one over SSH. A submodule that is not checked out gives
// a state without a Head, and no error. The read is the batch read of a
// single path, so the answer never differs from what the batch reports for
// the same submodule.
func (r *Repo) SubmoduleStateOf(path string) (SubmoduleState, error) {
	results, err := r.SubmoduleStates([]string{path})
	if err != nil {
		return SubmoduleState{Path: path}, err
	}
	return results[0].State, results[0].Err
}
