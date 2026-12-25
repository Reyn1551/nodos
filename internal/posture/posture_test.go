package posture

import (
	"strings"
	"testing"

	"github.com/reynboo/nodos/internal/protocol"
)

func ids(fs []Finding) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Severity+"="+f.ID)
	}
	return strings.Join(out, " ")
}

func TestHost(t *testing.T) {
	cases := []struct {
		name string
		h    *protocol.HostSecurity
		want string
	}{
		{"no snapshot", nil, ""},
		{"unknown is not a finding", &protocol.HostSecurity{SSHRootLogin: "unknown", SSHPasswordAuth: "unknown", Firewall: "unknown", Fail2ban: "inactive", AutoUpdates: "unknown"}, ""},
		{"hardened", &protocol.HostSecurity{SSHRootLogin: "no", SSHPasswordAuth: "no", Firewall: "active", Fail2ban: "inactive", AutoUpdates: "active"}, ""},
		{"root password", &protocol.HostSecurity{SSHRootLogin: "yes", SSHPasswordAuth: "yes", Fail2ban: "active"}, "critical=ssh_root_password"},
		{"password only", &protocol.HostSecurity{SSHRootLogin: "no", SSHPasswordAuth: "yes", Fail2ban: "inactive"}, "warning=ssh_password warning=no_fail2ban"},
		{"accounts", &protocol.HostSecurity{ExtraRootUsers: []string{"toor"}, EmptyPasswordUsers: []string{"bob"}}, "critical=empty_password critical=extra_root"},
		{"open database, firewall may block it", &protocol.HostSecurity{Firewall: "active", ListeningPorts: []protocol.ListeningPort{{Proto: "tcp", Port: 5432, Public: true, Process: "postgres"}}}, "warning=port_5432"},
		{"docker bypasses the firewall", &protocol.HostSecurity{Firewall: "active", ListeningPorts: []protocol.ListeningPort{{Proto: "tcp", Port: 5432, Public: true, Process: "docker-proxy"}}}, "critical=port_5432"},
		{"private and normal ports are fine", &protocol.HostSecurity{ListeningPorts: []protocol.ListeningPort{{Proto: "tcp", Port: 5432}, {Proto: "tcp", Port: 443, Public: true}}}, ""},
	}
	for _, c := range cases {
		if got := ids(Host(c.h, nil)); got != c.want {
			t.Errorf("%s: want %q, got %q", c.name, c.want, got)
		}
	}
	open := &protocol.HostSecurity{ListeningPorts: []protocol.ListeningPort{{Proto: "tcp", Port: 6379, Public: true, Process: "docker-proxy"}}}
	if got := Host(open, map[int]bool{6379: true}); len(got) != 0 {
		t.Errorf("port already reported for its container: %v", got)
	}
}

func TestContainer(t *testing.T) {
	got := ids(Container("db", &protocol.ContainerSecurity{Privileged: true, DockerSock: true, CapAdd: []string{"CAP_SYS_ADMIN", "NET_BIND_SERVICE"}, PublicPorts: []int{80, 3306}}))
	want := "critical=container:db:port_3306 warning=container:db:privileged warning=container:db:docker_sock warning=container:db:cap_sys_admin"
	if got != want {
		t.Errorf("want %q, got %q", want, got)
	}
	if got := Container("nodos-agent", &protocol.ContainerSecurity{DockerSock: true}); len(got) != 0 {
		t.Errorf("the agent needs the socket: %v", got)
	}
}
