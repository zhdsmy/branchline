// Package sshconfig reads the host list of an OpenSSH client configuration
// file and resolves the connection details of one host, without connecting.
package sshconfig

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The reading bounds of Hosts: a hostile or bloated configuration cannot
// keep the reader busy, and reaching a bound is silent — the list is
// complete as far as it goes.
const (
	hostFileBytes  = 1 << 20 // read of one file
	hostFileCount  = 256     // files read in one call, includes or not
	hostAliasCount = 2000    // aliases in the answer
	hostDepth      = 16      // Include nesting levels under the main file
)

// Hosts returns the host aliases of the OpenSSH client configuration at
// path, usually ~/.ssh/config: every pattern of a Host line that names one
// host, in the order the lines first appear and without duplicates. Patterns
// with * or ?, negated ones starting with ! and ones with whitespace inside
// double quotes are skipped, as they cannot name a host to pick.
//
// Include lines are read in place: their patterns may hold wildcards, expand
// sorted by name, and relative ones are resolved against the directory of
// path — the directory of ~/.ssh for the real configuration, as OpenSSH
// resolves them — however deeply nested the Include is. Unreadable or
// missing included files are skipped, a file already on the reading path
// is not read again, and nesting stops at 16 levels.
//
// A path that does not exist is an empty list, not an error. Only files are
// read; nothing runs ssh and nothing is written.
func Hosts(path string) ([]string, error) {
	r := &hostReader{
		baseDir: filepath.Dir(filepath.Clean(path)),
		chain:   map[string]bool{filepath.Clean(path): true},
	}
	err := r.readFile(path, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return r.aliases, nil
}

type hostReader struct {
	baseDir string
	chain   map[string]bool
	files   int
	aliases []string
	seen    map[string]bool
	full    bool
}

// readFile reads the first hostFileBytes of one configuration file at depth
// Include levels under the main one, collecting its Host patterns. An error
// is returned for the caller to judge: main-file errors matter, an included
// file's do not.
func (r *hostReader) readFile(path string, depth int) error {
	if r.full || r.files >= hostFileCount {
		return nil
	}
	r.files++
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	lines := bufio.NewReader(io.LimitReader(f, hostFileBytes))
	for {
		line, err := lines.ReadString('\n')
		r.readLine(line, depth)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return err
			}
			break
		}
		if r.full {
			break
		}
	}
	return nil
}

// readLine handles one configuration line, with or without its line ending.
func (r *hostReader) readLine(line string, depth int) {
	if r.full {
		return
	}
	line = strings.TrimRight(line, "\r\n")
	keyword, rest, ok := configKeyword(line)
	if !ok {
		return
	}
	switch keyword {
	case "host":
		for _, pattern := range configArgs(rest) {
			r.addPattern(pattern)
		}
	case "include":
		if depth >= hostDepth {
			return
		}
		for _, arg := range configArgs(rest) {
			for _, match := range r.expandInclude(arg) {
				if r.full {
					return
				}
				clean := filepath.Clean(match)
				if r.chain[clean] {
					continue
				}
				r.chain[clean] = true
				_ = r.readFile(match, depth+1)
				delete(r.chain, clean)
			}
		}
	}
}

// addPattern lists one Host pattern, unless it cannot name a single host or
// the answer is already full.
func (r *hostReader) addPattern(pattern string) {
	if r.full || pattern == "" {
		return
	}
	if strings.ContainsAny(pattern, "*?") || strings.HasPrefix(pattern, "!") || containsWhitespace(pattern) {
		return
	}
	if r.seen == nil {
		r.seen = map[string]bool{}
	}
	if r.seen[pattern] {
		return
	}
	r.seen[pattern] = true
	r.aliases = append(r.aliases, pattern)
	if len(r.aliases) >= hostAliasCount {
		r.full = true
	}
}

// expandInclude resolves one Include argument to the files it matches, sorted
// by name. A leading ~/ is the home directory; a relative pattern counts from
// the main file's directory, as OpenSSH counts it from ~/.ssh for the user
// configuration, whatever file the Include sits in.
func (r *hostReader) expandInclude(arg string) []string {
	pattern := arg
	switch {
	case pattern == "~" || strings.HasPrefix(pattern, "~/"):
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		pattern = home + pattern[1:]
	case !filepath.IsAbs(pattern):
		pattern = filepath.Join(r.baseDir, pattern)
	}
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil
	}
	return matches
}

// configKeyword reads the keyword of a configuration line and the rest of
// the line, accepting the keyword=value and keyword = value spellings beside
// whitespace. Keywords compare case-insensitively, so the returned keyword is
// lowercase. ok is false for empty lines and comments.
func configKeyword(line string) (keyword, rest string, ok bool) {
	line = strings.TrimLeft(line, " \t")
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	end := strings.IndexAny(line, " \t=")
	var after string
	if end < 0 {
		keyword, after = line, ""
	} else {
		keyword, after = line[:end], line[end:]
	}
	after = strings.TrimLeft(after, " \t")
	after = strings.TrimPrefix(after, "=")
	after = strings.TrimLeft(after, " \t")
	return strings.ToLower(keyword), after, true
}

// configArgs splits the arguments of a configuration line on unquoted
// whitespace. Double quotes group their content into one argument — the way
// a Host pattern can hold whitespace — and are not part of the argument.
// Matching OpenSSH, an unquoted # at the start of an argument begins an
// inline comment to the end of the line, while # inside quotes or mid-word
// is literal.
func configArgs(s string) []string {
	var args []string
	var current strings.Builder
	quoted, started := false, false
	flush := func() {
		if started {
			args = append(args, current.String())
			current.Reset()
			started = false
		}
	}
	for _, r := range s {
		switch {
		case r == '#' && !quoted && !started:
			return args
		case r == '"':
			quoted = !quoted
			started = true
		case (r == ' ' || r == '\t') && !quoted:
			flush()
		default:
			current.WriteRune(r)
			started = true
		}
	}
	flush()
	return args
}

func containsWhitespace(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

// Host is what ssh -G reports for one alias of the configuration: the host
// name to connect to, the login user when the configuration names one, and
// the port, 22 unless configured.
type Host struct {
	Alias    string
	HostName string
	User     string
	Port     int
}

// resolveTimeout bounds one ssh -G run, which only reads configuration and
// never connects. A shorter deadline of the caller's context wins.
const resolveTimeout = 5 * time.Second

// Resolve asks the ssh program for the configuration of one alias: it runs
// ssh -G, which prints the resolved configuration without connecting. ssh is
// the program path, looked up on PATH and at /usr/bin/ssh when empty.
// configFile, when not empty, is given with -F so the run reads only that
// file; tests use it to stay away from the user's own configuration.
//
// An alias that is empty, starts with - or holds whitespace or control
// characters is rejected before ssh runs. A failing ssh -G is an error with
// its standard error.
func Resolve(ctx context.Context, ssh, configFile, alias string) (Host, error) {
	if err := checkAlias(alias); err != nil {
		return Host{}, err
	}
	if ssh == "" {
		var err error
		ssh, err = exec.LookPath("ssh")
		if err != nil {
			ssh = "/usr/bin/ssh"
		}
	}
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()
	args := []string{"-G"}
	if configFile != "" {
		args = append(args, "-F", configFile)
	}
	args = append(args, alias)
	cmd := exec.CommandContext(ctx, ssh, args...)
	configureResolveCancel(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return Host{}, ctx.Err()
	}
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return Host{}, fmt.Errorf("ssh -G %s: %s", alias, msg)
		}
		return Host{}, fmt.Errorf("ssh -G %s: %v", alias, err)
	}
	return parseResolved(alias, stdout.Bytes())
}

// checkAlias refuses an alias ssh could read as an option or a shell could
// mangle. It runs before ssh so a bad alias never reaches a command line.
func checkAlias(alias string) error {
	switch {
	case alias == "":
		return errors.New("the host alias is empty")
	case strings.HasPrefix(alias, "-"):
		return fmt.Errorf("the host alias %q cannot start with -", alias)
	case !utf8.ValidString(alias):
		return fmt.Errorf("the host alias %q is not valid UTF-8", alias)
	}
	for _, r := range alias {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("the host alias %q holds whitespace or control characters", alias)
		}
	}
	return nil
}

// parseResolved reads the configuration ssh -G prints: one lowercase key and
// its value per line.
func parseResolved(alias string, out []byte) (Host, error) {
	host := Host{Alias: alias, Port: 22}
	var portText string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSuffix(line, "\r")
		key, value, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		switch key {
		case "hostname":
			host.HostName = value
		case "user":
			host.User = value
		case "port":
			portText = value
		}
	}
	if portText != "" {
		port, err := strconv.Atoi(portText)
		if err != nil {
			return Host{}, fmt.Errorf("ssh -G %s: the port %q is not a number", alias, portText)
		}
		host.Port = port
	}
	return host, nil
}
