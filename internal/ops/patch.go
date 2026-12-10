package ops

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// PatchFileSizeLimit is the largest patch text the patch actions move: the
// Apply Patch dialog reads no bigger file, Apply Patch from Clipboard takes
// no bigger clipboard text, and Copy as Patch writes no bigger patch. A
// patch bigger than 16 MiB is refused before it is read in, because its
// application through one stdin stream would hold the repository busy for a
// long time on what the user most likely picked by mistake. It is a variable
// rather than a constant so tests can shrink the ceiling instead of building
// patches of 16 MiB; production never changes it.
var PatchFileSizeLimit = 16 << 20

// ReadPatchFile reads at most PatchFileSizeLimit+1 bytes of path, so an
// oversized patch is refused without ever loading it whole. An unreadable,
// empty or oversized file is an error the menu flow shows as a toast; no
// dialog opens and git never runs for it.
func ReadPatchFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, int64(PatchFileSizeLimit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > PatchFileSizeLimit {
		return nil, fmt.Errorf("the file is larger than 16 MiB")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("the file is empty")
	}
	return data, nil
}

// ErrPatchExportSuperseded marks a local write skipped because a newer export
// targeting the same path superseded it before rename.
var ErrPatchExportSuperseded = errors.New("patch export superseded")

// WritePatchFile writes patch to path atomically: the content goes to a
// temporary file in the same directory first and is renamed over the target
// only once it is complete, so a write failing halfway never leaves half a
// patch behind and the target keeps its previous content until the rename.
// Replacing an existing regular file keeps its permission bits instead of
// widening them; a new file is created with mode 0644. Any failure or
// superseding export removes the temporary file.
func WritePatchFile(path, patch string, stillCurrent func() bool) error {
	dir := filepath.Dir(path)
	perm := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		perm = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	// On any failure after this the temporary file is removed; a successful
	// rename moves it to the target, where nothing removes it.
	complete := false
	defer func() {
		if !complete {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.WriteString(patch); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if stillCurrent != nil && !stillCurrent() {
		return ErrPatchExportSuperseded
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	complete = true
	return nil
}
