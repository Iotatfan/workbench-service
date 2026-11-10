package sources

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var ErrInvalidURL = errors.New("invalid tool URL")

var pagesHost = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,37}[a-z0-9])?\.github\.io$`)

// CanonicalURL follows browser dot-segment semantics, including encoded dots,
// while preserving repeated slashes, path case, query order and fragments.
func CanonicalURL(raw string) (string, string, error) {
	// Input length is enforced before canonicalization in ValidateInput. Stored
	// URLs may be longer after percent-encoding Unicode path characters.
	if !utf8.ValidString(raw) || strings.ContainsAny(raw, "\\\r\n\t\x00 ") {
		return "", "", ErrInvalidURL
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Opaque != "" || u.User != nil {
		return "", "", ErrInvalidURL
	}
	host := strings.ToLower(u.Hostname())
	if !pagesHost.MatchString(host) {
		return "", "", ErrInvalidURL
	}
	if strings.Contains(u.Host, ":") {
		port, err := strconv.Atoi(u.Port())
		if err != nil || port != 443 {
			return "", "", ErrInvalidURL
		}
	}
	u.Scheme, u.Host = "https", host
	segments := strings.Split(u.EscapedPath(), "/")
	stack := []string{}
	for i, segment := range segments {
		dot := strings.ReplaceAll(strings.ToLower(segment), "%2e", ".")
		switch dot {
		case ".", "..":
			if dot == ".." && len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			if i == len(segments)-1 {
				stack = append(stack, "")
			}
		default:
			stack = append(stack, segment)
		}
	}
	escaped := strings.Join(stack, "/")
	if escaped == "" {
		escaped = "/"
	}
	u.Path, err = url.PathUnescape(escaped)
	if err != nil {
		return "", "", ErrInvalidURL
	}
	u.RawPath = escaped
	canonical := u.String()
	// net/url has ForceQuery but no ForceFragment; browsers retain an empty #.
	if strings.HasSuffix(raw, "#") && u.Fragment == "" {
		canonical += "#"
	}
	return canonical, host, nil
}
