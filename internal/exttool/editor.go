package exttool

import (
	"os"
	"path/filepath"
	"strings"
)

// EditorCandidates are the editors the General settings offer, in the order
// the pop-up shows them. The display name is the bundle name minus its .app
// suffix.
var EditorCandidates = []string{
	"Cursor",
	"Visual Studio Code",
	"Zed",
	"Sublime Text",
	"BBEdit",
	"TextMate",
	"Xcode",
}

// NoSupportedEditorToast formats the toast Open in Editor shows when none of
// the candidate editors are installed, building the list from EditorCandidates
// so the message always tracks the candidate table.
func NoSupportedEditorToast() string {
	switch len(EditorCandidates) {
	case 0:
		return "No supported editor found."
	case 1:
		return "No supported editor found. Install " + EditorCandidates[0] + "."
	default:
		last := len(EditorCandidates) - 1
		return "No supported editor found. Install " +
			strings.Join(EditorCandidates[:last], ", ") +
			" or " + EditorCandidates[last] + "."
	}
}

// Editor is one installed editor: its display name and the full path of
// its application bundle, which is what open -a launches.
type Editor struct {
	Name string
	Path string
}

// EditorSearchDirs are the folders the app scans for editors:
// the system-wide Applications, the system image's own, and the user's.
func EditorSearchDirs() []string {
	dirs := []string{"/Applications", "/System/Applications"}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	return dirs
}

// ScanEditors returns the candidates installed under dirs, in candidate
// order. An editor counts when its <name>.app under one of the folders is a
// directory — a plain file of that name is no application — and the first
// folder holding it wins: the scan stops looking deeper once an editor is
// found. It only reads the file system; nothing is ever launched.
func ScanEditors(dirs []string) []Editor {
	var out []Editor
	for _, name := range EditorCandidates {
		for _, dir := range dirs {
			path := filepath.Join(dir, name+".app")
			if info, err := os.Stat(path); err == nil && info.IsDir() {
				out = append(out, Editor{Name: name, Path: path})
				break
			}
		}
	}
	return out
}

// EditorChoice resolves the editor to use: the saved one when the scan still
// finds it — a choice outlives the installation it was made on — or the
// first the scan found, which is also the answer when none was ever chosen.
// The zero value answers when no editor is installed at all.
func EditorChoice(saved string, editors []Editor) Editor {
	for _, ed := range editors {
		if ed.Name == saved {
			return ed
		}
	}
	if len(editors) > 0 {
		return editors[0]
	}
	return Editor{}
}
