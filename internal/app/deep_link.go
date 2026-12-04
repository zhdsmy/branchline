package app

import (
	"errors"
	"net/url"
	"strings"
	"unicode"
)

// Deep links of the branchline scheme open the application with a task. The
// first and only task is branchline://clone?url=<percent-encoded address>,
// which opens the Clone Repository dialog with the address filled in — the
// clone itself always waits for the user's own click, so a link can never
// run a git command on its own.
//
// The address rules are strict because a link arrives from outside the
// application: only https and ssh transport, never a local path or one of
// git's transport-helper forms (ext:: and its kin), no whitespace or control
// characters, no embedded credentials an error message could leak, and no
// leading dashes anywhere git or ssh could read as an option.

var (
	// errLinkNotSupported is the rejection of a link that is not the clone
	// task at all: another scheme, another host, or a path below clone.
	errLinkNotSupported = errors.New("not a supported branchline link")
	// errLinkBadAddress is the rejection of a clone link whose address is
	// missing, malformed, or not an https or ssh address the dialog may
	// prefill.
	errLinkBadAddress = errors.New("not an https or ssh clone address")
)

// deepLinkAddressMax is the longest address a link may carry, in bytes.
const deepLinkAddressMax = 2048

// parseCloneLink reads raw as a branchline clone link and returns the clone
// address it carries, decoded and validated. The answer is the address only;
// nothing is cloned here or anywhere downstream of this parse.
func parseCloneLink(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", errLinkNotSupported
	}
	// The scheme arrives lowercased from url.Parse but the host does not;
	// both compare case-insensitively because URL schemes and hosts are
	// case-insensitive by spec. A clone. or clone:443 host is not the task
	// this handler owns, so the host compares whole, port included.
	if !strings.EqualFold(u.Scheme, "branchline") ||
		!strings.EqualFold(u.Host, "clone") ||
		(u.Path != "" && u.Path != "/") {
		return "", errLinkNotSupported
	}
	values, ok := cloneLinkURLValues(u.RawQuery)
	if !ok || len(values) != 1 {
		return "", errLinkBadAddress
	}
	return validateCloneAddress(values[0])
}

// cloneLinkURLValues scans the raw query pair by pair instead of url.Query
// so a malformed pair cannot silently change the count of url parameters:
// the task requires exactly one, and url.Query drops pairs it cannot decode.
// Pairs of any other key are ignored however malformed they are. ok is false
// when a url value itself fails to decode.
func cloneLinkURLValues(rawQuery string) (values []string, ok bool) {
	for _, pair := range strings.Split(rawQuery, "&") {
		key, val, _ := strings.Cut(pair, "=")
		k, err := url.QueryUnescape(key)
		if err != nil || k != "url" {
			continue
		}
		v, err := url.QueryUnescape(val)
		if err != nil {
			return nil, false
		}
		values = append(values, v)
	}
	return values, true
}

// validateCloneAddress accepts exactly the clone addresses a link may carry:
// an https or ssh URL, or the scp-style [user@]host:path form ssh also reads.
// Everything else — other schemes, local paths, transport helpers, leading
// dashes, whitespace, control characters, oversized input — is rejected.
func validateCloneAddress(addr string) (string, error) {
	if len(addr) == 0 || len(addr) > deepLinkAddressMax {
		return "", errLinkBadAddress
	}
	for _, r := range addr {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", errLinkBadAddress
		}
	}
	if strings.Contains(addr, "://") {
		return validateCloneURL(addr)
	}
	return validateCloneSCP(addr)
}

// validateCloneURL accepts an https URL with a non-empty host and no
// password — credentials do not belong in a link a log or a screenshot could
// keep — or an ssh URL with a non-empty host, either of them without a
// leading dash in host or user. git reads any address containing :// as a
// URL, so nothing in this shape ever reaches the scp rules.
func validateCloneURL(addr string) (string, error) {
	u, err := url.Parse(addr)
	if err != nil {
		return "", errLinkBadAddress
	}
	host := u.Hostname()
	if host == "" || strings.HasPrefix(host, "-") {
		return "", errLinkBadAddress
	}
	switch {
	case strings.EqualFold(u.Scheme, "https"):
		// A bare username is ordinary for git hosting; it is the password
		// syntax that is refused, even an empty one after the colon.
		if _, hasPassword := u.User.Password(); hasPassword {
			return "", errLinkBadAddress
		}
		return addr, nil
	case strings.EqualFold(u.Scheme, "ssh"):
		if strings.HasPrefix(u.User.Username(), "-") {
			return "", errLinkBadAddress
		}
		return addr, nil
	}
	return "", errLinkBadAddress
}

// validateCloneSCP accepts the scp-style form [user@]host:path: no slash
// before the colon (or it would be a local path), a non-empty path, and no
// leading dash in host or user. A double colon ahead of any slash is git's
// transport-helper form — ext::command would run the command — and never
// parses as an scp address here, however deep inside the path it sits.
func validateCloneSCP(addr string) (string, error) {
	head := addr
	if slash := strings.IndexByte(addr, '/'); slash >= 0 {
		head = addr[:slash]
	}
	if strings.Contains(head, "::") {
		return "", errLinkBadAddress
	}
	colon := strings.IndexByte(addr, ':')
	if colon < 0 {
		return "", errLinkBadAddress
	}
	before, rest := addr[:colon], addr[colon+1:]
	if before == "" || rest == "" || strings.Contains(before, "/") {
		return "", errLinkBadAddress
	}
	user := ""
	host := before
	if at := strings.LastIndexByte(before, '@'); at >= 0 {
		user, host = before[:at], before[at+1:]
	}
	if host == "" || strings.HasPrefix(host, "-") || strings.HasPrefix(user, "-") {
		return "", errLinkBadAddress
	}
	return addr, nil
}
