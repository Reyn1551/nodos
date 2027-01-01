package api

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/reynboo/nodos/internal/auth"
	"github.com/reynboo/nodos/internal/crypto"
	"github.com/reynboo/nodos/internal/hub"
	"github.com/reynboo/nodos/internal/monitor"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/ratelimit"
	"github.com/reynboo/nodos/internal/store"
)

type Server struct {
	store    *store.Store
	hub      *hub.Hub
	vault    *crypto.Vault
	tm       *auth.TokenManager
	log      *slog.Logger
	staticFS fs.FS

	deployMu      sync.Mutex
	activeDeploys map[string]bool

	backupMu      sync.Mutex
	activeBackups map[string]bool

	notifier  *monitor.Notifier
	evaluator *monitor.Evaluator
	checker   *monitor.SyntheticChecker

	// commander sends commands to agents; it is the hub in production and a fake in tests.
	commander commander

	guard *loginGuard

	baseCtx   context.Context
	weakAdmin atomic.Bool
}

// commander is the subset of the hub used to run commands on agents.
type commander interface {
	SendCommand(ctx context.Context, nodeID string, req protocol.CommandRequest) (*protocol.CommandResponse, error)
	IsNodeConnected(nodeID string) bool
}

func NewServer(st *store.Store, h *hub.Hub, v *crypto.Vault, tm *auth.TokenManager, log *slog.Logger, staticFS fs.FS) *Server {
	s := &Server{
		store:         st,
		hub:           h,
		vault:         v,
		tm:            tm,
		log:           log,
		staticFS:      staticFS,
		activeDeploys: make(map[string]bool),
		activeBackups: make(map[string]bool),
		commander:     h,
		guard:         newLoginGuard(),
	}
	s.notifier = monitor.NewNotifier(log, s.defaultChannel)
	s.evaluator = monitor.NewEvaluator(st, h, s.notifier, s.openSecret, log)
	s.checker = monitor.NewSyntheticChecker(st, log)
	h.OnHostSecurity = s.processHostSecurity
	return s
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(securityHeadersMiddleware)
	r.Use(corsMiddleware)

	loginLimiter := ratelimit.New(10, time.Minute)
	enrollLimiter := ratelimit.New(10, time.Minute)
	ingestLimiter := ratelimit.New(120, time.Minute)

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "service": "nodos-control-plane"})
	})
	r.Get("/install.sh", s.handleInstallScript)
	r.Head("/install.sh", s.handleInstallScript)
	r.Get("/downloads/nodos-agent-linux-{arch}", s.handleDownloadAgentBinary)
	r.Head("/downloads/nodos-agent-linux-{arch}", s.handleDownloadAgentBinary)
	r.Get("/downloads/nodos-agent-linux-{arch:amd64|arm64}.sha256", s.handleDownloadAgentBinary)

	// Agent enrollment & WebSocket gateway
	r.With(enrollLimiter.Middleware).Post("/api/v1/agents/enroll", s.handleAgentEnroll)
	r.Get("/ws/agent", s.hub.HandleAgentWS)

	// Project SDK high-throughput telemetry ingestion (authenticated by X-Nodos-Key)
	r.With(ingestLimiter.Middleware).Post("/api/v1/ingest/telemetry", s.handleTelemetryIngest)

	// Public auth endpoints (rate-limited)
	r.With(loginLimiter.Middleware).Post("/api/v1/auth/login", s.handleLogin)
	r.With(loginLimiter.Middleware).Post("/api/v1/auth/login/totp", s.handleLoginTOTP)

	// WebSocket live stream (accepts a short-lived ws_live ticket in the query string)
	r.With(auth.WSMiddleware(s.tm, s.checkSession)).Get("/ws/live", s.handleLiveWS)

	// Protected user routes
	r.Group(func(pr chi.Router) {
		pr.Use(auth.Middleware(s.tm, s.checkSession))

		pr.Get("/api/v1/auth/me", s.handleMe)
		pr.Post("/api/v1/auth/ws-ticket", s.handleWSTicket)
		pr.Get("/api/v1/auth/totp/status", s.handleTOTPStatus)
		pr.Post("/api/v1/auth/totp/setup", s.handleTOTPSetup)
		pr.Post("/api/v1/auth/totp/enable", s.handleTOTPEnable)
		pr.Post("/api/v1/auth/totp/disable", s.handleTOTPDisable)
		pr.Post("/api/v1/auth/totp/recovery-codes", s.handleRecoveryCodes)
		pr.Get("/api/v1/auth/sessions", s.handleListSessions)
		pr.Delete("/api/v1/auth/sessions/{id}", s.handleRevokeSession)
		pr.Post("/api/v1/auth/sessions/revoke-others", s.handleRevokeOtherSessions)
		pr.Post("/api/v1/auth/logout", s.handleLogout)
		pr.Post("/api/v1/auth/password", s.handleChangePassword)
		pr.Get("/api/v1/audit-logs", s.handleListAuditLogs)
		pr.Get("/api/v1/overview", s.handleOverview)
		pr.Get("/api/v1/inbox", s.handleInbox)
		pr.Get("/api/v1/security", s.handleSecurity)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/dismissals", s.handleDismiss)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/dismissals/restore", s.handleRestoreDismissed)

		// Instance settings (notification channel, digest, schedules)
		pr.Get("/api/v1/settings", s.handleGetSettings)
		pr.With(auth.RequireRole("owner", "admin")).Put("/api/v1/settings", s.handleUpdateSettings)
		pr.With(auth.RequireRole("owner", "admin")).Post("/api/v1/settings/notify-test", s.handleNotifyTest)
		pr.With(auth.RequireRole("owner", "admin")).Post("/api/v1/settings/digest-now", s.handleDigestNow)

		// VPS Nodes
		pr.Get("/api/v1/nodes", s.handleListNodes)
		pr.Get("/api/v1/nodes/{id}", s.handleGetNode)
		pr.Get("/api/v1/nodes/{id}/metrics", s.handleGetNodeMetrics)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/nodes/bootstrap-token", s.handleCreateBootstrapToken)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/nodes/{id}/command", s.handleNodeCommand)
		pr.With(auth.RequireRole("owner", "admin")).Delete("/api/v1/nodes/{id}", s.handleDeleteNode)

		// Projects, Deployments & Secrets
		pr.Get("/api/v1/projects", s.handleListProjects)
		pr.Get("/api/v1/projects/{id}", s.handleGetProject)
		pr.Get("/api/v1/projects/{id}/deployments", s.handleListDeployments)
		pr.Get("/api/v1/deployments/{id}", s.handleGetDeployment)
		pr.Get("/api/v1/projects/{id}/secrets", s.handleListSecrets)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/projects", s.handleCreateProject)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Patch("/api/v1/projects/{id}", s.handleUpdateProject)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/projects/{id}/audit", s.handleAuditProject)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/projects/{id}/discover-apis", s.handleDiscoverProjectAPIs)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/projects/{id}/auto-link-docker", s.handleAutoLinkProjectDocker)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/projects/{id}/discover-databases", s.handleDiscoverProjectDatabases)
		pr.With(auth.RequireRole("owner", "admin")).Delete("/api/v1/projects/{id}", s.handleDeleteProject)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/projects/{id}/sync-manifest", s.handleSyncManifest)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/projects/{id}/deploy", s.handleDeployProject)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Put("/api/v1/projects/{id}/secrets", s.handleUpdateSecrets)
		pr.With(auth.RequireRole("owner", "admin")).Delete("/api/v1/projects/{id}/secrets/{secretId}", s.handleDeleteSecret)

		// Docker & Compose
		pr.Get("/api/v1/docker/containers", s.handleListContainers)
		pr.Get("/api/v1/docker/{nodeId}/containers/{cid}/logs", s.handleContainerLogs)
		pr.Get("/api/v1/docker/{nodeId}/compose", s.handleGetCompose)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/docker/{nodeId}/containers/{cid}/action", s.handleContainerAction)
		// A compose file can mount the whole server into a container, so writing one equals root access.
		pr.With(auth.RequireRole("owner", "admin")).Put("/api/v1/docker/{nodeId}/compose", s.handleApplyCompose)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Patch("/api/v1/docker/containers/{id}/project", s.handleAssignContainerProject)

		// Databases
		pr.Get("/api/v1/databases", s.handleListDatabases)
		pr.Get("/api/v1/databases/{id}/backups", s.handleListDBBackups)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/databases", s.handleCreateDatabase)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/databases/discover", s.handleDiscoverAllDatabases)
		pr.With(auth.RequireRole("owner", "admin")).Delete("/api/v1/databases/{id}", s.handleDeleteDatabase)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/databases/{id}/health", s.handleCheckDatabaseHealth)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Patch("/api/v1/databases/{id}/project", s.handleAssignDatabaseProject)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Patch("/api/v1/databases/{id}/schedule", s.handleUpdateBackupSchedule)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/databases/{id}/backups", s.handleTriggerDBBackup)
		pr.With(auth.RequireRole("owner", "admin")).Post("/api/v1/databases/{id}/restore", s.handleRestoreDBBackup)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/databases/{id}/query", s.handleDBQuery)

		// APIs & Errors
		pr.Get("/api/v1/apis", s.handleListAPIEndpoints)
		pr.Get("/api/v1/apis/metrics", s.handleListAPIMetrics)
		pr.Get("/api/v1/errors", s.handleListErrorGroups)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/apis", s.handleCreateAPIEndpoint)
		pr.Get("/api/v1/apis/{id}/history", s.handleAPIEndpointHistory)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Patch("/api/v1/apis/{id}", s.handleUpdateAPIEndpoint)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/apis/{id}/check", s.handleCheckAPIEndpointNow)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/errors/{id}/resolve", s.handleResolveErrorGroup)
		pr.With(auth.RequireRole("owner", "admin")).Delete("/api/v1/apis/{id}", s.handleDeleteAPIEndpoint)

		// Alerts, Incidents & Maintenance
		pr.Get("/api/v1/alerts/rules", s.handleListAlertRules)
		pr.Get("/api/v1/incidents", s.handleListIncidents)
		pr.Get("/api/v1/incidents/trend", s.handleIncidentTrend)
		pr.Get("/api/v1/maintenance", s.handleListMaintenance)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/alerts/rules", s.handleCreateAlertRule)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Patch("/api/v1/alerts/rules/{id}", s.handleToggleAlertRule)
		pr.With(auth.RequireRole("owner", "admin")).Delete("/api/v1/alerts/rules/{id}", s.handleDeleteAlertRule)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/incidents/{id}/ack", s.handleAckIncident)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/incidents/{id}/resolve", s.handleResolveIncident)
		pr.With(auth.RequireRole("owner", "admin", "operator")).Post("/api/v1/maintenance", s.handleCreateMaintenance)
		pr.With(auth.RequireRole("owner", "admin")).Delete("/api/v1/maintenance/{id}", s.handleDeleteMaintenance)
	})

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/ws/") {
			writeError(w, http.StatusNotFound, "endpoint not found")
			return
		}
		if s.staticFS != nil {
			s.serveSPA(w, r)
			return
		}
		writeError(w, http.StatusNotFound, "not found")
	})

	return r
}

func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	cleaned := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if cleaned == "" || cleaned == "." {
		cleaned = "index.html"
	}
	f, err := s.staticFS.Open(cleaned)
	if err != nil && strings.HasPrefix(cleaned, "assets/") {
		// A missing build file must not be answered with index.html: the browser would cache HTML as JS.
		http.NotFound(w, r)
		return
	}
	if err != nil {
		cleaned = "index.html"
		f, err = s.staticFS.Open(cleaned)
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}
	defer f.Close()

	if stat, err := f.Stat(); err == nil && stat.IsDir() {
		f2, err2 := s.staticFS.Open("index.html")
		if err2 != nil {
			http.NotFound(w, r)
			return
		}
		defer f2.Close()
		f = f2
		cleaned = "index.html"
	}

	if strings.HasPrefix(cleaned, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable") // names contain a content hash
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if rs, ok := f.(io.ReadSeeker); ok {
		http.ServeContent(w, r, cleaned, time.Time{}, rs)
		return
	}
	http.NotFound(w, r)
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		w.Header().Set(
			"Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' https://fonts.gstatic.com; img-src 'self' data:; connect-src 'self' ws: wss:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none';",
		)
		next.ServeHTTP(w, r)
	})
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		w.Header().Add("Vary", "Origin")

		if origin != "" {
			if isOriginAllowed(origin, r.Host) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Nodos-Key")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			} else if r.Method == http.MethodOptions {
				writeError(w, http.StatusForbidden, "origin not allowed")
				return
			}
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isOriginAllowed(origin, reqHost string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if reqHost != "" && strings.EqualFold(u.Host, reqHost) {
		return true
	}
	// Loopback browser origins (Vite dev server, SSH tunnels) are only trusted when the
	// control plane itself is reached over loopback, so a public deployment never
	// accepts credentialed requests from arbitrary localhost apps.
	if isLoopbackHost(u.Hostname()) && isLoopbackHost(hostnameOf(reqHost)) {
		return true
	}
	if raw := strings.TrimSpace(os.Getenv("NODOS_ALLOWED_ORIGINS")); raw != "" {
		for _, allowed := range strings.Split(raw, ",") {
			if strings.EqualFold(strings.TrimSpace(allowed), origin) {
				return true
			}
		}
	}
	return false
}

func isLoopbackHost(h string) bool {
	h = strings.ToLower(strings.Trim(strings.TrimSpace(h), "[]"))
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func hostnameOf(hostport string) string {
	if u, err := url.Parse("http://" + hostport); err == nil {
		return u.Hostname()
	}
	return hostport
}
