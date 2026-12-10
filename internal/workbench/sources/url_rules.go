package sources

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

var ErrInvalidURL = errors.New("invalid tool URL")

const dnsLabel = `[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?`

var (
	pagesHost         = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,37}[a-z0-9])?\.github\.io$`)
	dnsHostname       = regexp.MustCompile(`^(?:` + dnsLabel + `\.)+` + dnsLabel + `$`)
	numericFinalLabel = regexp.MustCompile(`\.(?:[0-9]+|0x[0-9a-f]*)$`)
)

// IsGitHubPagesHost reports whether a canonical hostname is a Pages account host.
func IsGitHubPagesHost(host string) bool {
	return pagesHost.MatchString(host)
}

func canonicalHostname(raw string) (string, error) {
	// Match ASCII before case normalization and enforce the approval table's DNS limits.
	if len(raw) > 253 || !dnsHostname.MatchString(raw) {
		return "", ErrInvalidURL
	}
	host := strings.ToLower(raw)
	// Browsers treat numeric final labels as IPv4 address candidates.
	if numericFinalLabel.MatchString(host) {
		return "", ErrInvalidURL
	}
	switch host {
	case "github.io", "github.com", "www.github.com":
		return "", ErrInvalidURL
	}
	if strings.HasSuffix(host, ".github.io") && !IsGitHubPagesHost(host) {
		return "", ErrInvalidURL
	}
	// Validate A-labels without applying IDNA hyphen rules to ordinary DNS labels.
	for label := range strings.SplitSeq(host, ".") {
		if !strings.HasPrefix(label, "xn--") {
			continue
		}
		ascii, err := idna.Lookup.ToASCII(label)
		if err != nil || ascii != label {
			return "", ErrInvalidURL
		}
	}
	return host, nil
}

// CanonicalURL follows browser dot-segment semantics, including encoded dots,
// while preserving repeated slashes, path case, query order and fragments.
func CanonicalURL(raw string) (string, string, error) {
	// Input length is enforced before canonicalization in ValidateInput. Stored
	// URLs may be longer after percent-encoding Unicode path characters.
	if !utf8.ValidString(raw) || strings.ContainsAny(raw, "\\\r\n\t\x00 ") {
		return "", "", ErrInvalidURL
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Opaque != "" || u.User != nil || strings.ContainsAny(u.Host, "[]") {
		return "", "", ErrInvalidURL
	}
	host, err := canonicalHostname(u.Hostname())
	if err != nil {
		return "", "", err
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
