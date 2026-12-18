package security

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	reContainerID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	reUnitName    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9@._:-]{0,127}$`)
	reHostHeader  = regexp.MustCompile(`^[a-zA-Z0-9.-]+(:[0-9]{1,5})?$`)
	reIPv6Host    = regexp.MustCompile(`^\[[0-9a-fA-F:]+\](:[0-9]{1,5})?$`)
)

// AllowPrivateTargets reports whether private/loopback target URLs are explicitly enabled via env.
func AllowPrivateTargets() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("NODOS_ALLOW_PRIVATE_TARGETS")), "true")
}

// ValidateHTTPURL parses a URL, restricts to http/https without userinfo, and checks destination IP policy.
func ValidateHTTPURL(raw string, allowPrivate bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("url is required")
	}
	if strings.ContainsAny(trimmed, "\r\n\x00") {
		return nil, errors.New("url contains invalid control characters")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, errors.New("only http and https URLs are permitted")
	}
	if u.User != nil {
		return nil, errors.New("url userinfo credentials are not permitted")
	}
	host := u.Hostname()
	if host == "" {
		return nil, errors.New("url hostname is required")
	}

	if ip, err := netip.ParseAddr(host); err == nil {
		if isBlockedAddr(ip, allowPrivate) {
			return nil, fmt.Errorf("destination IP %s is blocked by SSRF policy", ip.String())
		}
		return u, nil
	}

	if strings.EqualFold(host, "localhost") && !allowPrivate {
		return nil, errors.New("localhost destination is blocked by SSRF policy")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err == nil {
		for _, a := range addrs {
			if parsed, ok := netip.AddrFromSlice(a.IP); ok {
				if isBlockedAddr(parsed, allowPrivate) {
					return nil, fmt.Errorf("resolved IP %s for %s is blocked by SSRF policy", parsed.String(), host)
				}
			}
		}
	}
	return u, nil
}

func isBlockedAddr(addr netip.Addr, allowPrivate bool) bool {
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return true
	}
	// Always block cloud metadata IPv4 169.254.0.0/16 and 100.64.0.0/10 carrier/shared space when metadata-like
	if addr.Is4() {
		b := addr.As4()
		if b[0] == 0 || (b[0] == 169 && b[1] == 254) {
			return true
		}
		if !allowPrivate && b[0] == 100 && b[1] >= 64 && b[1] <= 127 {
			return true
		}
	}
	if !allowPrivate && (addr.IsLoopback() || addr.IsPrivate()) {
		return true
	}
	return false
}

// NewSafeHTTPClient builds an HTTP client that re-validates resolved IPs at dial time and on every redirect hop.
func NewSafeHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			var approved string
			for _, ipAddr := range ips {
				parsed, ok := netip.AddrFromSlice(ipAddr.IP)
				if !ok || isBlockedAddr(parsed, allowPrivate) {
					return nil, fmt.Errorf("connection to %s blocked by SSRF policy", ipAddr.IP.String())
				}
				if approved == "" {
					approved = parsed.Unmap().String()
				}
			}
			if approved == "" {
				return nil, errors.New("no valid IP addresses resolved")
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(approved, port))
		},
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("stopped after 5 redirects")
			}
			_, err := ValidateHTTPURL(req.URL.String(), allowPrivate)
			return err
		},
	}
}

func ValidateContainerID(id string) error {
	if !reContainerID.MatchString(id) || strings.Contains(id, "..") {
		return errors.New("invalid container id")
	}
	return nil
}

func ValidateTailLines(raw string) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return 120, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 1 || n > 5000 {
		return 0, errors.New("tail must be an integer between 1 and 5000")
	}
	return n, nil
}

func ValidateUnitName(unit string) error {
	if !reUnitName.MatchString(unit) || strings.Contains(unit, "..") {
		return errors.New("invalid systemd unit name")
	}
	return nil
}

func ValidateDBArg(val string, required bool) error {
	if val == "" {
		if required {
			return errors.New("required database parameter missing")
		}
		return nil
	}
	if strings.HasPrefix(val, "-") {
		return errors.New("database argument must not start with '-'")
	}
	if strings.ContainsAny(val, "\r\n\x00;|&$`") {
		return errors.New("database argument contains unsafe characters")
	}
	if len(val) > 256 {
		return errors.New("database argument too long")
	}
	return nil
}

// ValidateComposePath ensures compose operations target only compose YAML files inside allowed root directories.
func ValidateComposePath(p string) (string, error) {
	if strings.TrimSpace(p) == "" || strings.ContainsRune(p, '\x00') {
		return "", errors.New("compose path is required")
	}
	clean := filepath.Clean(p)
	if !filepath.IsAbs(clean) {
		return "", errors.New("compose path must be absolute")
	}
	base := strings.ToLower(filepath.Base(clean))
	switch base {
	case "docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml":
	default:
		return "", errors.New("compose filename must be docker-compose.yml, docker-compose.yaml, compose.yml, or compose.yaml")
	}

	roots := []string{"/srv", "/opt", "/home", "/var/apps"}
	if extra := strings.TrimSpace(os.Getenv("NODOS_COMPOSE_ROOTS")); extra != "" {
		for _, r := range strings.Split(extra, ",") {
			if cr := filepath.Clean(strings.TrimSpace(r)); cr != "" && filepath.IsAbs(cr) {
				roots = append(roots, cr)
			}
		}
	}

	if !isUnderAnyRoot(clean, roots) {
		return "", fmt.Errorf("compose path must reside under allowed roots (%s)", strings.Join(roots, ", "))
	}

	// Verify existing parent does not escape via symlink
	parent := filepath.Dir(clean)
	if realParent, err := filepath.EvalSymlinks(parent); err == nil {
		if !isUnderAnyRoot(realParent, roots) {
			return "", errors.New("compose parent symlink escapes allowed roots")
		}
	}
	return clean, nil
}

// ValidateBackupPath ensures backup restore reads only .sql.gz, .rdb.gz, or .sqlite.gz snapshots inside authorized backup directories.
func ValidateBackupPath(p string, allowedDirs []string) (string, error) {
	if strings.TrimSpace(p) == "" || strings.ContainsRune(p, '\x00') {
		return "", errors.New("backup_path is required")
	}
	clean := filepath.Clean(p)
	if !filepath.IsAbs(clean) || (!strings.HasSuffix(clean, ".sql.gz") && !strings.HasSuffix(clean, ".rdb.gz") && !strings.HasSuffix(clean, ".sqlite.gz")) {
		return "", errors.New("backup_path must be an absolute .sql.gz, .rdb.gz, or .sqlite.gz file")
	}
	if !isUnderAnyRoot(clean, allowedDirs) {
		return "", errors.New("backup_path must reside inside the authorized backup directory")
	}
	realPath, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", err
	}
	if !isUnderAnyRoot(realPath, allowedDirs) {
		return "", errors.New("backup_path symlink escapes backup directory")
	}
	return realPath, nil
}

func isUnderAnyRoot(target string, roots []string) bool {
	for _, root := range roots {
		r := filepath.Clean(root)
		if target == r || strings.HasPrefix(target, r+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func SanitizePublicHost(hostHeader string) (string, error) {
	h := strings.TrimSpace(hostHeader)
	if reHostHeader.MatchString(h) || reIPv6Host.MatchString(h) {
		return h, nil
	}
	return "", errors.New("invalid Host header")
}
