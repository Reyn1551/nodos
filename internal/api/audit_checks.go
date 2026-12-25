package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/reynboo/nodos/internal/posture"
	"github.com/reynboo/nodos/internal/security"
	"github.com/reynboo/nodos/internal/store"
)

// exposedFile is a path that must never be public. match looks at the start of the body, so a site
// that answers every path with its home page is not reported.
type exposedFile struct {
	path  string
	match *regexp.Regexp
	html  bool // the real page is HTML
}

var (
	reGitConfig  = regexp.MustCompile(`(?m)^\[(core|remote)\b`)
	reSQLDump    = regexp.MustCompile(`(?i)(-- (MySQL|MariaDB|PostgreSQL)|CREATE TABLE|INSERT INTO|PRAGMA foreign_keys)`)
	rePrivateKey = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)

	exposedFiles = []exposedFile{
		{path: "/.env", match: reEnvLine},
		{path: "/.env.local", match: reEnvLine},
		{path: "/.env.production", match: reEnvLine},
		{path: "/.env.backup", match: reEnvLine},
		{path: "/.git/HEAD", match: regexp.MustCompile(`^(ref: refs/|[0-9a-f]{40})`)},
		{path: "/.git/config", match: reGitConfig},
		{path: "/.aws/credentials", match: regexp.MustCompile(`(?i)aws_secret_access_key`)},
		{path: "/.npmrc", match: regexp.MustCompile(`_authToken=|_password=`)},
		{path: "/id_rsa", match: rePrivateKey},
		{path: "/backup.sql", match: reSQLDump},
		{path: "/dump.sql", match: reSQLDump},
		{path: "/database.sql", match: reSQLDump},
		{path: "/docker-compose.yml", match: regexp.MustCompile(`(?m)^services:\s*$`)},
		{path: "/wp-config.php.bak", match: regexp.MustCompile(`DB_PASSWORD`)},
		{path: "/phpinfo.php", match: regexp.MustCompile(`(?i)<title>[^<]*phpinfo\(\)`), html: true},
		{path: "/server-status", match: regexp.MustCompile(`Apache Server Status`), html: true},
		{path: "/actuator/env", match: regexp.MustCompile(`"propertySources"`)},
	}
)

func (f exposedFile) found(body string) bool {
	if !f.html {
		low := strings.ToLower(body)
		if strings.Contains(low, "<!doctype") || strings.Contains(low, "<html") {
			return false
		}
	}
	return f.match.MatchString(body)
}

func noRedirectClient(allowPrivate bool) *http.Client {
	c := security.NewSafeHTTPClient(5*time.Second, allowPrivate)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

// probeExposedFiles returns the sensitive paths that are publicly readable, four requests at a time.
func probeExposedFiles(ctx context.Context, baseURL string, allowPrivate bool) []string {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client := noRedirectClient(allowPrivate)
	sem := make(chan struct{}, 4)
	var mu sync.Mutex
	var wg sync.WaitGroup
	var out []string
	for _, f := range exposedFiles {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if body, code, ok := probeSensitivePath(ctx, client, baseURL+f.path); ok && code == http.StatusOK && f.found(body) {
				mu.Lock()
				out = append(out, f.path)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	sort.Strings(out)
	return out
}

var (
	reVersionedServer = regexp.MustCompile(`/\d`)
	reSessionCookie   = regexp.MustCompile(`(?i)(sess|sid|auth|token|jwt|login)`)
)

const corsProbeOrigin = "https://cors-check.invalid"

// liveSecurityChecks inspects the live site beyond the basic header checks. resp is the answer of the
// home page after redirects; its body is not used.
func liveSecurityChecks(ctx context.Context, baseURL string, resp *http.Response, allowPrivate bool, now time.Time) []ProjectAuditCheck {
	checks := []ProjectAuditCheck{}
	add := func(id, title, status string, minor bool, detail, fix string) {
		checks = append(checks, ProjectAuditCheck{ID: id, Category: "Security", Title: title, Status: status, Minor: minor, Detail: detail, Fix: fix})
	}
	client := noRedirectClient(allowPrivate)
	https := strings.HasPrefix(strings.ToLower(baseURL), "https://")

	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		exp := resp.TLS.PeerCertificates[0].NotAfter
		days := int(exp.Sub(now).Hours() / 24)
		detail := fmt.Sprintf("Valid until %s (%d days).", exp.Format("2006-01-02"), days)
		const fix = "Check that automatic renewal runs (certbot renew --dry-run, or the Caddy and Traefik logs). Certificates normally renew about 30 days before they expire."
		switch {
		case days <= 7:
			add("tls_cert", "TLS Certificate Expiry", "fail", false, detail, fix)
		case days <= 20:
			add("tls_cert", "TLS Certificate Expiry", "warn", false, detail, fix)
		default:
			add("tls_cert", "TLS Certificate Expiry", "pass", false, detail, "")
		}
	}

	if u, err := url.Parse(baseURL); err == nil && https && u.Port() == "" {
		plain := "http://" + u.Host + "/"
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, plain, nil)
		req.Header.Set("User-Agent", "Nodos-ProjectAudit/1.0")
		if pr, err := client.Do(req); err != nil {
			add("http_redirect", "HTTP Redirects to HTTPS", "pass", false, "Port 80 does not answer, so nothing is served unencrypted.", "")
		} else {
			_ = pr.Body.Close()
			switch {
			case pr.StatusCode >= 300 && pr.StatusCode < 400 && strings.HasPrefix(strings.ToLower(pr.Header.Get("Location")), "https://"):
				add("http_redirect", "HTTP Redirects to HTTPS", "pass", false, fmt.Sprintf("%s answers with a %d redirect to HTTPS.", plain, pr.StatusCode), "")
			case pr.StatusCode < 400:
				add("http_redirect", "HTTP Redirects to HTTPS", "warn", false, fmt.Sprintf("%s answers with HTTP %d instead of redirecting to HTTPS.", plain, pr.StatusCode),
					"Redirect port 80 to HTTPS in the web server, or turn on Always Use HTTPS in Cloudflare.")
			default:
				add("http_redirect", "HTTP Redirects to HTTPS", "pass", false, fmt.Sprintf("Plain HTTP is refused (HTTP %d).", pr.StatusCode), "")
			}
		}
	}

	if cookies := resp.Cookies(); len(cookies) > 0 {
		var weak []string
		for _, c := range cookies {
			var miss []string
			if https && !c.Secure {
				miss = append(miss, "Secure")
			}
			if !c.HttpOnly && reSessionCookie.MatchString(c.Name) && !strings.Contains(strings.ToLower(c.Name), "csrf") && !strings.Contains(strings.ToLower(c.Name), "xsrf") {
				miss = append(miss, "HttpOnly")
			}
			if len(miss) > 0 {
				weak = append(weak, c.Name+" ("+strings.Join(miss, ", ")+")")
			}
		}
		if len(weak) > 0 {
			add("cookie_flags", "Cookie Protection", "warn", false, "Cookies without protective flags: "+strings.Join(weak, "; "),
				"Set Secure on every cookie and HttpOnly on session cookies in your framework's session settings, so scripts and plain HTTP cannot read them.")
		} else {
			add("cookie_flags", "Cookie Protection", "pass", false, fmt.Sprintf("%d cookie(s) checked, all with the right flags.", len(cookies)), "")
		}
	}

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL, nil)
	req.Header.Set("User-Agent", "Nodos-ProjectAudit/1.0")
	req.Header.Set("Origin", corsProbeOrigin)
	if cr, err := client.Do(req); err == nil {
		_ = cr.Body.Close()
		if cr.Header.Get("Access-Control-Allow-Origin") == corsProbeOrigin && strings.EqualFold(cr.Header.Get("Access-Control-Allow-Credentials"), "true") {
			add("cors_policy", "Cross-Origin Access (CORS)", "fail", false, "The site allows every origin to send requests with cookies, so any web page can read data of a logged-in visitor.",
				"Allow only your own domains in the CORS settings, never the value of the Origin header as it comes in.")
		} else {
			add("cors_policy", "Cross-Origin Access (CORS)", "pass", false, "Other sites cannot read responses that carry cookies.", "")
		}
	}

	if resp.Header.Get("Content-Security-Policy") == "" {
		add("csp", "Content Security Policy", "warn", true, "No Content-Security-Policy header, so an injected script would run without limits.",
			"Start with Content-Security-Policy-Report-Only: default-src 'self', watch the browser console, then switch to the enforcing header.")
	} else {
		add("csp", "Content Security Policy", "pass", true, "A Content-Security-Policy header is set.", "")
	}

	var leaks []string
	if v := resp.Header.Get("Server"); reVersionedServer.MatchString(v) {
		leaks = append(leaks, "Server: "+v)
	}
	for _, h := range []string{"X-Powered-By", "X-AspNet-Version"} {
		if v := resp.Header.Get(h); v != "" {
			leaks = append(leaks, h+": "+v)
		}
	}
	if len(leaks) > 0 {
		add("info_disclosure", "Software Version Disclosure", "warn", true, "Response headers reveal the software in use: "+strings.Join(leaks, "; "),
			"Remove them: `server_tokens off;` in Nginx, `expose_php = Off` in PHP, `app.disable('x-powered-by')` in Express, `poweredByHeader: false` in Next.js.")
	} else {
		add("info_disclosure", "Software Version Disclosure", "pass", true, "Response headers do not reveal software versions.", "")
	}
	return checks
}

// containerHardeningCheck summarizes the security findings of a project's containers.
// It returns nil when no agent has inspected them yet.
func containerHardeningCheck(linked []store.ContainerRecord) *ProjectAuditCheck {
	inspected := 0
	var critical, warnings []posture.Finding
	for _, c := range linked {
		if c.Security == nil {
			continue
		}
		inspected++
		for _, f := range posture.Container(c.Name, c.Security) {
			if f.Severity == "critical" {
				critical = append(critical, f)
			} else {
				warnings = append(warnings, f)
			}
		}
	}
	if inspected == 0 {
		return nil
	}
	chk := &ProjectAuditCheck{ID: "container_hardening", Category: "Security", Title: "Container Isolation and Open Ports", Status: "pass",
		Detail: fmt.Sprintf("%d container(s) checked: no privileged mode, no Docker socket, no public database port.", inspected)}
	all := append(critical, warnings...)
	if len(all) == 0 {
		return chk
	}
	chk.Status = "warn"
	if len(critical) > 0 {
		chk.Status = "fail"
	}
	titles := make([]string, 0, len(all))
	for _, f := range all {
		titles = append(titles, f.Title)
	}
	chk.Detail = strings.Join(titles, "; ") + "."
	chk.Fix = all[0].Fix
	return chk
}
