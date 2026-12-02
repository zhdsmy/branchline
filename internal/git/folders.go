package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// folderListMax bounds the folder names one listing returns and, on a
// server, the names it sends: at most one more, so the sender can tell a
// full listing from a cut one.
const folderListMax = 5000

// ErrNotAFolder says the path of a folder listing exists but is not a
// folder.
var ErrNotAFolder = errors.New("the path is not a folder")

// FolderList is the content of one folder, for browsing a machine or a
// server for a place to put a repository. Whether any folder is a
// repository is not part of it.
type FolderList struct {
	// Path is the absolute path of the listed folder. On a server it is
	// the logical path: symbolic links on the way are not resolved.
	Path string
	// Folders are the names of the subfolders, without their path, sorted
	// case-insensitively with the exact spelling breaking ties.
	Folders []string
	// Truncated says the folder held more than Folders shows.
	Truncated bool
}

// ListFolders lists the subfolders of the executor's Dir on this machine or
// on its server. Hidden subfolders and symbolic links to folders count;
// plain files, links to files and dangling links do not. Names are returned
// exactly as they are — spaces, quotes, newlines and non-ASCII letters
// survive — and at most folderListMax come back, with Truncated set when
// the folder holds more.
//
// A missing folder is an fs.ErrNotExist error, one that cannot be entered
// or read is fs.ErrPermission, and a path that exists but is not a folder
// is ErrNotAFolder, the same on both sides. Anything else, a broken
// connection or a canceled context, comes back as it happened.
func ListFolders(ctx context.Context, ex Executor) (FolderList, error) {
	switch e := ex.(type) {
	case *LocalExecutor:
		return listLocalFolders(ctx, e.Dir)
	case *SSHExecutor:
		return listRemoteFolders(ctx, e)
	}
	return FolderList{}, fmt.Errorf("cannot list folders with executor %T", ex)
}

// validateLocalFolder checks that dir is an absolute path naming an existing,
// readable, and searchable folder on this machine, returning its cleaned
// logical path. Missing paths wrap fs.ErrNotExist, non-folders wrap
// ErrNotAFolder, and folders lacking read or search permission wrap
// fs.ErrPermission.
func validateLocalFolder(ctx context.Context, dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("the folder %q is not an absolute path", dir)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	root := filepath.Clean(dir)
	info, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%w: %s", ErrNotAFolder, dir)
	}
	// Probing "<dir>/." requires search (+x) permission on the folder itself,
	// matching the server side's "[ -x ]" check even when the folder is empty.
	dot := root + string(filepath.Separator) + "."
	if strings.HasSuffix(root, string(filepath.Separator)) {
		dot = root + "."
	}
	if _, err := os.Stat(dot); err != nil {
		return "", err
	}
	// Opening the directory checks read (+r) permission before callers inspect
	// anything inside it, matching the server side's "[ -r ]" check.
	f, err := os.Open(root)
	if err != nil {
		return "", err
	}
	_ = f.Close()
	return root, nil
}

// listLocalFolders lists Dir on this machine. Dir must be absolute: a
// relative path of a process-wide working directory is never what the
// caller browsed to.
func listLocalFolders(ctx context.Context, dir string) (FolderList, error) {
	root, err := validateLocalFolder(ctx, dir)
	if err != nil {
		return FolderList{}, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return FolderList{}, err
	}
	var names []string
	for _, entry := range entries {
		if len(names) > folderListMax {
			break
		}
		info, err := os.Stat(filepath.Join(root, entry.Name()))
		if err != nil {
			continue
		}
		if info.IsDir() {
			names = append(names, entry.Name())
		}
	}
	return folderList(root, names), nil
}

// parseRemoteFolderHeader parses the NUL-terminated status and logical root
// path emitted by remoteFolderEnterScript, returning the root path and the
// remaining NUL-terminated fields.
func parseRemoteFolderHeader(out []byte, dir, op string) (string, [][]byte, error) {
	fields := bytes.Split(out, []byte{0})
	if len(fields) < 2 {
		return "", nil, fmt.Errorf("the server answered %q to the %s of %s", printableAnswer(out), op, dir)
	}
	switch status := string(fields[0]); status {
	case "NOTEXIST":
		return "", nil, fmt.Errorf("%w: %s", fs.ErrNotExist, dir)
	case "NOTDIR":
		return "", nil, fmt.Errorf("%w: %s", ErrNotAFolder, dir)
	case "PERM":
		return "", nil, fmt.Errorf("%w: %s", fs.ErrPermission, dir)
	case "ERROR":
		return "", nil, fmt.Errorf("the folder %s could not be opened", dir)
	case "OK":
	default:
		return "", nil, fmt.Errorf("the server answered %q to the %s of %s", printableAnswer(out), op, dir)
	}
	// The answer is status, path and the remaining fields, each closed by a
	// NUL; what follows the last NUL is empty. Anything else means the bytes
	// were cut or the server could not print NULs at all.
	if len(fields) < 3 || len(fields[len(fields)-1]) != 0 {
		return "", nil, fmt.Errorf("the server's answer to the %s of %s was cut short", op, dir)
	}
	root := string(fields[1])
	if root == "" || !strings.HasPrefix(root, "/") {
		return "", nil, fmt.Errorf("the server reported no absolute path for %s", dir)
	}
	return root, fields[2 : len(fields)-1], nil
}

// listRemoteFolders lists Dir on the server in one connection. The script
// is POSIX sh and needs nothing a BusyBox server lacks — no git, no find,
// no ls -0: the shell's own glob and test builtin do the work, and printf's
// NUL keeps names with newlines apart.
func listRemoteFolders(ctx context.Context, e *SSHExecutor) (FolderList, error) {
	out, err := e.RunShell(ctx, folderListScript(e.Dir))
	if err != nil {
		return FolderList{}, err
	}
	dir, rest, err := parseRemoteFolderHeader(out, e.Dir, "folder listing")
	if err != nil {
		return FolderList{}, err
	}
	var names []string
	for _, field := range rest {
		if len(field) == 0 {
			return FolderList{}, fmt.Errorf("the server's answer to the folder listing of %s was cut short", e.Dir)
		}
		names = append(names, string(field))
	}
	return folderList(dir, names), nil
}

// printableAnswer abbreviates a corrupt server answer for the error without
// spreading its control characters.
func printableAnswer(out []byte) string {
	s := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, string(out))
	if len(s) > 80 {
		s = s[:80] + "…"
	}
	return s
}

// folderList sorts the names and cuts them at folderListMax. Both sides
// collect at most one name more than that, so a longer list always means
// the folder held more.
func folderList(dir string, names []string) FolderList {
	slices.SortFunc(names, func(a, b string) int {
		if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	list := FolderList{Path: dir, Folders: names}
	if len(names) > folderListMax {
		list.Folders = names[:folderListMax]
		list.Truncated = true
	}
	return list
}

// remoteFolderEnterScript returns a single-line POSIX sh prologue (without
// "!" so non-POSIX login shells pass it unchanged to /bin/sh) that validates
// dir, enters it with CDPATH cleared, and prints "OK\0<logical-path>\0" on
// stdout using $PWD (which cd sets without losing trailing newlines in folder
// names). On a folder error it prints the status word and exits 0.
func remoteFolderEnterScript(dir string) string {
	p := RemotePath(dir)
	var b strings.Builder
	b.WriteString("CDPATH=; ")
	if !strings.HasPrefix(dir, "/") && dir != "~" && !strings.HasPrefix(dir, "~/") {
		b.WriteString("cd >/dev/null 2>&1 || { printf 'PERM\\000'; exit 0; }; ")
	}
	b.WriteString("if [ -e " + p + " ]; then :; else printf 'NOTEXIST\\000'; exit 0; fi; ")
	b.WriteString("if [ -d " + p + " ]; then :; else printf 'NOTDIR\\000'; exit 0; fi; ")
	b.WriteString("if [ -r " + p + " ] && [ -x " + p + " ]; then :; else printf 'PERM\\000'; exit 0; fi; ")
	b.WriteString("if cd -- " + p + " >/dev/null 2>&1; then :; else printf 'ERROR\\000'; exit 0; fi; ")
	b.WriteString("if [ -n \"$PWD\" ]; then :; else printf 'ERROR\\000'; exit 0; fi; ")
	b.WriteString("printf 'OK\\000%s\\000' \"$PWD\"; ")
	return b.String()
}

// folderListScript is the POSIX sh script one folder listing runs on the
// server. It answers on standard output as NUL-closed fields: an error
// status alone, or OK, the logical path of the folder and the name of every
// subfolder, stopping one past folderListMax. Test's -e follows symbolic
// links, so a link to a folder is a folder and a dangling one is nothing.
// The glob covers hidden names but never . or .., and an unmatched glob
// stays literal, which -d then correctly denies.
func folderListScript(dir string) string {
	return remoteFolderEnterScript(dir) + "\n" +
		"n=0\n" +
		"for f in * .[!.]* ..?*; do\n" +
		"  if [ -d \"$f\" ]; then\n" +
		"    n=$((n + 1))\n" +
		"    if [ \"$n\" -gt " + strconv.Itoa(folderListMax+1) + " ]; then break; fi\n" +
		"    printf '%s\\000' \"$f\"\n" +
		"  fi\n" +
		"done\n" +
		"exit 0\n"
}
