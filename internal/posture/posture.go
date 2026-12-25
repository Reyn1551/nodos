// Package posture turns raw host and container settings into security findings with a fix.
package posture

import (
	"fmt"
	"strings"

	"github.com/reynboo/nodos/internal/protocol"
)

// Finding is one security problem. ID is stable, so an accepted risk stays accepted.
type Finding struct {
	ID       string `json:"id"`
	Severity string `json:"severity"` // critical | warning | info
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Fix      string `json:"fix"`
}

// sensitivePorts are services that should never be reachable from the internet directly.
var sensitivePorts = map[int]string{
	1433:  "SQL Server",
	2375:  "Docker API without TLS",
	3306:  "MySQL",
	5432:  "PostgreSQL",
	5984:  "CouchDB",
	6379:  "Redis",
	8086:  "InfluxDB",
	9042:  "Cassandra",
	9200:  "Elasticsearch",
	11211: "Memcached",
	27017: "MongoDB",
}

// SensitiveService names the service behind a port that should stay private, or returns "".
func SensitiveService(port int) string { return sensitivePorts[port] }

// Host checks a server. containerPorts are host ports already reported by Container for a container
// on this server, so the same open database is not listed twice.
func Host(h *protocol.HostSecurity, containerPorts map[int]bool) []Finding {
	out := []Finding{}
	if h == nil {
		return out
	}
	add := func(id, sev, title, detail, fix string) {
		out = append(out, Finding{ID: id, Severity: sev, Title: title, Detail: detail, Fix: fix})
	}

	switch {
	case h.SSHPasswordAuth == "yes" && h.SSHRootLogin == "yes":
		add("ssh_root_password", "critical", "root can log in over SSH with a password",
			"Bots try root passwords on every public server. One guessed password gives full control.",
			"Install your SSH key, then set `PermitRootLogin prohibit-password` and `PasswordAuthentication no` in /etc/ssh/sshd_config.d/99-hardening.conf and run `sudo systemctl reload ssh` (`sshd` on RHEL and Fedora). Keep the current session open until a new login works.")
	case h.SSHPasswordAuth == "yes":
		add("ssh_password", "warning", "SSH accepts passwords",
			"Password logins can be guessed. Key logins cannot.",
			"Install your SSH key, then set `PasswordAuthentication no` in /etc/ssh/sshd_config.d/99-hardening.conf and run `sudo systemctl reload ssh` (`sshd` on RHEL and Fedora). Keep the current session open until a new login works.")
	}
	if h.SSHPasswordAuth == "yes" && h.Fail2ban == "inactive" {
		add("no_fail2ban", "warning", "Nothing blocks repeated SSH login attempts",
			fmt.Sprintf("Password login is on and fail2ban is not running. %d failed logins were seen in the last 24 hours.", h.FailedLogins),
			"Run `sudo apt install fail2ban` (or `dnf install fail2ban`) and `sudo systemctl enable --now fail2ban`, or turn password login off.")
	}
	if h.Firewall == "inactive" {
		add("no_firewall", "warning", "No active firewall found",
			"Every service that listens on a public address is reachable from the internet. If your provider has its own firewall in front of the server, accept this risk instead.",
			"Run `sudo ufw allow OpenSSH`, allow the web ports you use (`sudo ufw allow 80,443/tcp`), then `sudo ufw enable`. Ports published by Docker bypass ufw, so bind those to 127.0.0.1.")
	}
	if len(h.EmptyPasswordUsers) > 0 {
		add("empty_password", "critical", "Accounts without a password: "+strings.Join(h.EmptyPasswordUsers, ", "),
			"Anyone who reaches a login prompt can use these accounts.",
			"Lock each one with `sudo passwd -l <user>`, or set a password.")
	}
	if len(h.ExtraRootUsers) > 0 {
		add("extra_root", "critical", "Extra accounts with root rights (uid 0): "+strings.Join(h.ExtraRootUsers, ", "),
			"Only root should have uid 0. An unexpected one is a common sign of a break-in.",
			"Check who created the account with `sudo grep <user> /var/log/auth.log*`. Remove it, or give it its own uid and use sudo.")
	}
	seen := map[int]bool{}
	for _, p := range h.ListeningPorts {
		name := sensitivePorts[p.Port]
		if name == "" || p.Proto != "tcp" || !p.Public || containerPorts[p.Port] || seen[p.Port] {
			continue
		}
		seen[p.Port] = true
		sev, note := "critical", "It listens on every network interface."
		if h.Firewall == "active" && !strings.HasPrefix(p.Process, "docker") {
			sev, note = "warning", "It listens on every network interface. The firewall may block it, but one wrong rule would expose it."
		}
		add(fmt.Sprintf("port_%d", p.Port), sev, fmt.Sprintf("%s listens on a public address (port %d)", name, p.Port),
			note, "Bind the service to 127.0.0.1 or a private address, or block the port in the firewall.")
	}
	if h.AutoUpdates == "inactive" {
		add("no_auto_updates", "info", "Security updates are not installed automatically",
			"Known holes stay open until someone runs the update by hand.",
			"Run `sudo apt install unattended-upgrades && sudo dpkg-reconfigure -plow unattended-upgrades`, or enable `dnf-automatic.timer` on RHEL and Fedora.")
	}
	return out
}

// Container checks how much a container is separated from its host.
func Container(name string, cs *protocol.ContainerSecurity) []Finding {
	out := []Finding{}
	if cs == nil {
		return out
	}
	add := func(id, sev, title, detail, fix string) {
		out = append(out, Finding{ID: "container:" + name + ":" + id, Severity: sev, Title: title, Detail: detail, Fix: fix})
	}
	for _, p := range cs.PublicPorts {
		if svc := sensitivePorts[p]; svc != "" {
			add(fmt.Sprintf("port_%d", p), "critical", fmt.Sprintf("%s in container %s is published to the internet (port %d)", svc, name, p),
				"Docker publishes ports past ufw, so the host firewall does not protect it.",
				fmt.Sprintf("In the compose file change `\"%d:...\"` to `\"127.0.0.1:%d:...\"`, or remove the port and use the Docker network, then recreate the container.", p, p))
		}
	}
	if cs.Privileged {
		add("privileged", "warning", "Container "+name+" runs privileged",
			"Code running inside it can take over the whole server.",
			"Remove `privileged: true` and add only the capability or device it needs.")
	}
	if cs.DockerSock && !strings.Contains(name, "nodos-agent") {
		add("docker_sock", "warning", "Container "+name+" can control Docker",
			"The Docker socket is mounted inside, which equals root access on the server.",
			"Remove the /var/run/docker.sock mount, or put a filtering socket proxy in between.")
	}
	for _, c := range cs.CapAdd {
		up := strings.TrimPrefix(strings.ToUpper(c), "CAP_")
		if up == "ALL" || up == "SYS_ADMIN" || up == "SYS_MODULE" || up == "SYS_PTRACE" {
			add("cap_"+strings.ToLower(up), "warning", fmt.Sprintf("Container %s has the powerful capability %s", name, up),
				"It lets code inside escape to the server in many setups.",
				"Remove it from `cap_add` unless the program really needs it.")
		}
	}
	return out
}

// Rank orders severities: a higher number is worse.
func Rank(severity string) int {
	switch severity {
	case "critical":
		return 3
	case "warning":
		return 2
	case "info":
		return 1
	}
	return 0
}
