package api

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/reynboo/nodos/internal/auth"
	"github.com/reynboo/nodos/internal/protocol"
	"github.com/reynboo/nodos/internal/security"
)

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	stats, err := s.store.GetOverviewStats(r.Context(), r.URL.Query().Get("range"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	nodes, err := s.store.ListNodes(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nodes})
}

func (s *Server) handleGetNode(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	node, err := s.store.GetNode(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "node not found")
		return
	}
	containers, _ := s.store.ListContainers(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{
		"node":       node,
		"containers": containers,
		"connected":  s.hub.IsNodeConnected(node.ID),
	})
}

func resolvePublicBaseURL(r *http.Request) (string, error) {
	if pub := strings.TrimSpace(os.Getenv("NODOS_PUBLIC_URL")); pub != "" {
		return strings.TrimRight(pub, "/"), nil
	}
	host, err := security.SanitizePublicHost(r.Host)
	if err != nil {
		return "", err
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s", scheme, host), nil
}

func (s *Server) handleCreateBootstrapToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NodeName string `json:"node_name"`
	}
	if r.ContentLength > 0 {
		if err := decodeJSONLimit(w, r, &req, 64*1024); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request payload")
			return
		}
	}
	nodeName := cleanLine(req.NodeName)
	if len(nodeName) > 64 || strings.ContainsAny(nodeName, `"'`+"`$;|&") {
		writeError(w, http.StatusBadRequest, "invalid node_name")
		return
	}

	baseURL, err := resolvePublicBaseURL(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid Host header")
		return
	}

	claims := auth.UserFromContext(r.Context())
	createdBy := "owner"
	if claims != nil {
		createdBy = claims.Email
	}
	raw, bt, err := s.store.CreateBootstrapToken(r.Context(), nodeName, createdBy)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	installCmd := fmt.Sprintf("curl -sSL %s/install.sh | sudo sh -s -- --server %s --token %s", baseURL, baseURL, raw)
	if bt.NodeName != "" {
		installCmd += fmt.Sprintf(" --node-name %q", bt.NodeName)
	}
	s.audit(r, "node.bootstrap_token", "vps_node", bt.ID, "Generated enrollment token for "+bt.NodeName)
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":           raw,
		"meta":            bt,
		"install_command": installCmd,
		"manual_command":  fmt.Sprintf("nodos-agent --server %s --token %s", baseURL, raw),
	})
}

func (s *Server) handleAgentEnroll(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token    string `json:"token"`
		Hostname string `json:"hostname"`
		NodeName string `json:"node_name"`
	}
	if err := decodeJSONLimit(w, r, &req, 64*1024); err != nil || strings.TrimSpace(req.Token) == "" {
		writeError(w, http.StatusBadRequest, "token is required")
		return
	}
	hostname := cleanLine(req.Hostname)
	nodeName := cleanLine(req.NodeName)
	if len(hostname) > 128 || len(nodeName) > 64 {
		writeError(w, http.StatusBadRequest, "hostname or node_name exceeds maximum length")
		return
	}

	node, secret, err := s.store.ConsumeBootstrapTokenAndEnroll(r.Context(), strings.TrimSpace(req.Token), hostname, nodeName)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	_ = s.store.AppendAuditLog(r.Context(), "agent", node.Name, r.RemoteAddr, "agent.enrolled", "vps_node", node.ID, "Enrolled hostname "+hostname)
	writeJSON(w, http.StatusOK, map[string]any{
		"node_id":      node.ID,
		"node_name":    node.Name,
		"agent_secret": secret,
	})
}

func (s *Server) handleGetNodeMetrics(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	rangeParam := r.URL.Query().Get("range")
	dur := time.Hour
	switch rangeParam {
	case "24h":
		dur = 24 * time.Hour
	case "7d":
		dur = 7 * 24 * time.Hour
	}
	pts, err := s.store.GetNodeMetrics(r.Context(), id, time.Now().UTC().Add(-dur), 300)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": pts})
}

func (s *Server) handleNodeCommand(w http.ResponseWriter, r *http.Request) {
	nodeID := chi.URLParam(r, "id")
	var req protocol.CommandRequest
	if err := decodeJSON(w, r, &req); err != nil || req.Action == "" {
		writeError(w, http.StatusBadRequest, "action is required")
		return
	}

	claims := auth.UserFromContext(r.Context())
	switch req.Action {
	case "shell_exec":
		if claims == nil || !strings.EqualFold(claims.Role, "owner") {
			writeError(w, http.StatusForbidden, "shell_exec requires owner role")
			return
		}
		cmdText := strings.TrimSpace(req.Target)
		if cmdText == "" {
			cmdText = strings.TrimSpace(req.Args["cmd"])
		}
		if cmdText == "" || len(cmdText) > 2048 {
			writeError(w, http.StatusBadRequest, "command must be between 1 and 2048 characters")
			return
		}
		if err := security.ValidateSafeShellCommand(cmdText); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	case "systemd_action":
		if err := security.ValidateUnitName(req.Target); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		op := req.Args["op"]
		if op != "start" && op != "stop" && op != "restart" && op != "reload" {
			writeError(w, http.StatusBadRequest, "unsupported systemd op")
			return
		}
	case "systemd_logs":
		if err := security.ValidateUnitName(req.Target); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := security.ValidateTailLines(req.Args["lines"]); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	case "os_update_status":
		req.Target, req.Args = "", nil
	case "os_update_start":
		if claims == nil || (!strings.EqualFold(claims.Role, "owner") && !strings.EqualFold(claims.Role, "admin")) {
			writeError(w, http.StatusForbidden, "installing updates requires owner or admin role")
			return
		}
		if !protocol.ValidUpdateScope(req.Args["scope"]) {
			writeError(w, http.StatusBadRequest, "scope must be refresh, security or all")
			return
		}
		req.Target, req.Args = "", map[string]string{"scope": req.Args["scope"]}
	case "process_signal":
		pid, err := strconv.Atoi(req.Target)
		if err != nil || pid <= 1 {
			writeError(w, http.StatusBadRequest, "invalid target pid")
			return
		}
		sig := req.Args["signal"]
		if sig != "" && sig != "SIGTERM" && sig != "SIGKILL" {
			writeError(w, http.StatusBadRequest, "signal must be SIGTERM or SIGKILL")
			return
		}
	case "process_stop_permanent":
		if claims == nil || (!strings.EqualFold(claims.Role, "owner") && !strings.EqualFold(claims.Role, "admin")) {
			writeError(w, http.StatusForbidden, "process_stop_permanent requires owner or admin role")
			return
		}
		pid, err := strconv.Atoi(req.Target)
		if err != nil || pid <= 1 {
			writeError(w, http.StatusBadRequest, "invalid target pid")
			return
		}
		password := ""
		if req.Args != nil {
			password = req.Args["password"]
			delete(req.Args, "password")
		}
		if password == "" {
			writeError(w, http.StatusUnauthorized, "account password is required")
			return
		}
		u, uerr := s.store.GetUserByID(r.Context(), claims.UserID)
		if uerr != nil {
			writeError(w, http.StatusUnauthorized, "invalid account password")
			return
		}
		if !s.confirmPassword(w, u, password, "invalid account password") {
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "unsupported node action")
		return
	}

	if req.Action != "os_update_status" { // polled every few seconds and changes nothing
		s.audit(r, "node."+req.Action, "vps_node", nodeID, fmt.Sprintf("target=%s args=%v", req.Target, req.Args))
	}
	resp, err := s.hub.SendCommand(r.Context(), nodeID, req)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.store.DeleteNode(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "node.delete", "vps_node", id, "Removed VPS node")
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleDownloadAgentBinary(w http.ResponseWriter, r *http.Request) {
	arch := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "arch")))
	if arch != "amd64" && arch != "arm64" {
		writeError(w, http.StatusNotFound, "unsupported agent architecture")
		return
	}

	binName := "nodos-agent-linux-" + arch
	candidates := make([]string, 0, 4)
	if dir := strings.TrimSpace(os.Getenv("NODOS_AGENT_BIN_DIR")); dir != "" {
		candidates = append(candidates, filepath.Join(dir, binName))
	}
	candidates = append(candidates,
		filepath.Join("/opt/nodos-downloads", binName),
		filepath.Join("bin", binName),
	)
	if arch == runtime.GOARCH {
		candidates = append(candidates, filepath.Join("bin", "nodos-agent"))
	}

	var found string
	for _, p := range candidates {
		info, err := os.Stat(p)
		if err == nil && !info.IsDir() {
			found = p
			break
		}
	}
	if found == "" {
		writeError(w, http.StatusNotFound, fmt.Sprintf("agent binary %s not found on control plane", binName))
		return
	}

	if strings.HasSuffix(r.URL.Path, ".sha256") {
		sum, err := fileSHA256(found)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not read the agent binary")
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = fmt.Fprintf(w, "%s  %s\n", sum, binName)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, binName))
	http.ServeFile(w, r, found)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Server) handleInstallScript(w http.ResponseWriter, r *http.Request) {
	defaultServer, err := resolvePublicBaseURL(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid Host header")
		return
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	script := fmt.Sprintf(`#!/usr/bin/env sh
set -eu

SERVER="%s"
TOKEN=""
UPDATE=0
NODE_NAME="$(hostname)"

while [ "$#" -gt 0 ]; do
  case "$1" in
    --server) SERVER="$2"; shift 2 ;;
    --token) TOKEN="$2"; shift 2 ;;
    --node-name) NODE_NAME="$2"; shift 2 ;;
    --update) UPDATE=1; shift ;;
    *) shift ;;
  esac
done

SERVER="${SERVER%%/}"
if [ "$UPDATE" = 1 ]; then
  if [ ! -f /etc/nodos/agent.json ]; then
    echo "Error: /etc/nodos/agent.json not found, so there is no agent to update here. Run the install command from the dashboard instead." >&2
    exit 1
  fi
elif [ -z "$TOKEN" ]; then
  echo "Error: --token is required" >&2
  exit 1
fi

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) BIN_ARCH="amd64" ;;
  aarch64|arm64) BIN_ARCH="arm64" ;;
  *) echo "Unsupported arch: $ARCH" >&2; exit 1 ;;
esac

BIN_PATH="/usr/local/bin/nodos-agent"
DOWNLOAD_URL="${SERVER}/downloads/nodos-agent-linux-${BIN_ARCH}"
echo "[nodos-agent] Downloading agent binary from $DOWNLOAD_URL..."

fetch() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$1" -o "$2"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$2" "$1"
  else
    echo "Error: curl or wget is required to download nodos-agent" >&2
    exit 1
  fi
}
trap 'rm -f "${BIN_PATH}.tmp" "${BIN_PATH}.sha256"' EXIT
fetch "$DOWNLOAD_URL" "${BIN_PATH}.tmp"
fetch "${DOWNLOAD_URL}.sha256" "${BIN_PATH}.sha256"
WANT="$(cut -d' ' -f1 "${BIN_PATH}.sha256")"
if command -v sha256sum >/dev/null 2>&1; then
  GOT="$(sha256sum "${BIN_PATH}.tmp" | cut -d' ' -f1)"
  if [ -z "$WANT" ] || [ "$WANT" != "$GOT" ]; then
    echo "Error: the download is damaged (checksum mismatch). Nothing was changed, please try again." >&2
    exit 1
  fi
else
  echo "[nodos-agent] sha256sum is not installed, skipping the checksum test."
fi

chmod 0755 "${BIN_PATH}.tmp"
mv -f "${BIN_PATH}.tmp" "$BIN_PATH"

if [ "$UPDATE" = 1 ]; then
  if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
    # Older installs capped the agent at 48M, too little for apt to read its package cache.
    # Only that old default is raised; a limit somebody chose stays.
    UNIT="/etc/systemd/system/nodos-agent.service"
    if [ -f "$UNIT" ] && grep -qx 'MemoryMax=48M' "$UNIT"; then
      sed -i 's/^MemoryMax=48M$/MemoryMax=160M/' "$UNIT"
      systemctl daemon-reload
      echo "[nodos-agent] Memory limit raised from 48M to 160M."
    fi
    systemctl restart nodos-agent
    echo "[nodos-agent] Updated and restarted."
  else
    echo "[nodos-agent] Updated $BIN_PATH. Restart the agent process to use it."
  fi
  exit 0
fi

echo "[nodos-agent] Enrolling node '$NODE_NAME' ($BIN_ARCH) to $SERVER..."

mkdir -p /etc/nodos
"$BIN_PATH" --server "$SERVER" --token "$TOKEN" --node-name "$NODE_NAME" --config /etc/nodos/agent.json --enroll-only
chmod 0600 /etc/nodos/agent.json

if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
  cat >/etc/systemd/system/nodos-agent.service <<EOF
[Unit]
Description=Nodos VPS Monitoring & Control Agent
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
Environment="GOMEMLIMIT=12MiB" "GOGC=50"
ExecStart=$BIN_PATH --config /etc/nodos/agent.json
Restart=always
RestartSec=5
LimitNOFILE=65536
MemoryMax=160M

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable --now nodos-agent
  echo "[nodos-agent] Service started and connected."
else
  echo "[nodos-agent] Enrolled successfully at /etc/nodos/agent.json, but systemd is not active on this host."
  echo "[nodos-agent] Start manually with: $BIN_PATH --config /etc/nodos/agent.json"
fi
`, strings.TrimRight(defaultServer, "/"))
	_, _ = w.Write([]byte(script))
}
