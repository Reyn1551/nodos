package collector

import (
	"strings"
	"testing"
	"time"

	"github.com/reynboo/nodos/internal/protocol"
)

func TestReadSSHDSettings(t *testing.T) {
	got := map[string]string{}
	var included []string
	readSSHDSettings(strings.NewReader("# comment\nInclude /etc/ssh/sshd_config.d/*.conf\nPasswordAuthentication no\nPasswordAuthentication yes\nport=2222\nPermitRootLogin \"without-password\"\nMatch User bob\n  X11Forwarding yes\n"),
		got, func(p string) { included = append(included, p) })
	if got["passwordauthentication"] != "no" || got["port"] != "2222" || got["permitrootlogin"] != "without-password" || got["x11forwarding"] != "" || len(included) != 1 {
		t.Fatalf("%v %v", got, included)
	}
}

func TestFirewallRules(t *testing.T) {
	drop := "table inet filter {\n\tchain input {\n\t\ttype filter hook input priority filter; policy drop;\n\t}\n}"
	catchAll := "table inet filter {\n\tchain input {\n\t\ttype filter hook input priority filter; policy accept;\n\t\ttcp dport 22 accept\n\t\tcounter packets 5 bytes 300 reject\n\t}\n}"
	fail2ban := "table inet f2b-table {\n\tchain f2b-chain {\n\t\ttype filter hook input priority filter - 1; policy accept;\n\t\ttcp dport 22 ip saddr @addr-set-sshd reject\n\t}\n}"
	forward := "table ip filter {\n\tchain FORWARD {\n\t\ttype filter hook forward priority filter; policy drop;\n\t\tdrop\n\t}\n}"
	for name, c := range map[string]struct {
		rules string
		want  bool
	}{"policy drop": {drop, true}, "catch-all reject": {catchAll, true}, "fail2ban only": {fail2ban, false}, "docker forward": {forward, false}} {
		if got := nftBlocksInput(c.rules); got != c.want {
			t.Errorf("nft %s: got %v", name, got)
		}
	}
	if !iptablesBlocksInput("-P INPUT DROP") || !iptablesBlocksInput("-P INPUT ACCEPT\n-A INPUT -j REJECT --reject-with icmp-host-prohibited") ||
		iptablesBlocksInput("-P INPUT ACCEPT\n-A INPUT -p tcp -m multiport --dports 22 -j f2b-sshd\n-A INPUT -s 1.2.3.4/32 -j DROP") {
		t.Error("iptables")
	}
}

func TestInspectAccounts(t *testing.T) {
	root, empty := inspectAccounts("root:x:0:0:root:/root:/bin/bash\ntoor:x:0:0::/root:/bin/sh\nbob:x:1000:1000::/home/bob:/bin/bash\nftp:x:14:50::/:/usr/sbin/nologin\n",
		"root:$6$x:1::::::\nbob::1::::::\nftp::1::::::\n")
	if strings.Join(root, ",") != "toor" || strings.Join(empty, ",") != "bob" {
		t.Fatalf("root=%v empty=%v", root, empty)
	}
}

func TestParseProcNet(t *testing.T) {
	const head = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	line := func(addr, state, inode string) string {
		return "   0: " + addr + " 00000000:0000 " + state + " 00000000:00000000 00:00000000 00000000     0        0 " + inode + " 1\n"
	}
	var got []string
	parseProcNet(strings.NewReader(head+
		line("0100007F:1538", "0A", "1")+ // 127.0.0.1:5432
		line("00000000:0016", "0A", "2")+ // 0.0.0.0:22
		line("00000000000000000000000000000000:01BB", "0A", "3")+ // [::]:443
		line("0101A8C0:0050", "0A", "4")+ // 192.168.1.1:80
		line("00000000:9999", "01", "5")), // established
		"tcp", func(p protocol.ListeningPort, inode string) {
			s := p.Address + " " + inode
			if p.Public {
				s += " public"
			}
			got = append(got, s)
		})
	want := "127.0.0.1 1|0.0.0.0 2 public|:: 3 public|192.168.1.1 4"
	if strings.Join(got, "|") != want {
		t.Fatalf("want %s\ngot  %s", want, strings.Join(got, "|"))
	}
}

func TestLoginCounter(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	log := `Dec 31 11:00:00 vps sshd[1]: Accepted publickey for old from 203.0.113.1 port 1 ssh2: ED25519
Dec 31 13:00:00 vps sshd[2]: Accepted publickey for deploy from 203.0.113.1 port 1 ssh2: ED25519
2026-01-01T09:00:00.123456+00:00 vps sshd-session[3]: Accepted password for deploy from 203.0.113.1 port 2 ssh2
Jan  1 10:00:00 vps sshd[4]: Invalid user admin from 198.51.100.1 port 3
Jan  1 10:00:01 vps sshd[4]: Failed password for invalid user admin from 198.51.100.1 port 3 ssh2
Jan  1 10:00:02 vps sshd[5]: Failed password for root from 198.51.100.2 port 4 ssh2
Jan  1 10:00:03 vps sshd[6]: Invalid user x from 10.0.0.1 port 1 from 198.51.100.2 port 5
Jan  1 10:00:04 vps sudo[7]: Accepted publickey for evil from 6.6.6.6 port 1
1767261600.5 vps sshd[8]: Failed password for root from 198.51.100.2 port 6 ssh2
`
	c := newLoginCounter(now.Add(-24 * time.Hour))
	c.read(strings.NewReader(log), now)
	h := &protocol.HostSecurity{}
	c.fill(h)
	if len(h.AcceptedLogins) != 1 || h.AcceptedLogins[0].User != "deploy" || h.AcceptedLogins[0].Count != 2 {
		t.Fatalf("accepted: %+v", h.AcceptedLogins)
	}
	if h.FailedLogins != 4 || h.FailedSources[0].IP != "198.51.100.2" || h.FailedSources[0].Count != 3 {
		t.Fatalf("failed=%d %+v", h.FailedLogins, h.FailedSources)
	}
}

func TestDescribePorts(t *testing.T) {
	text, public := describePorts([]rawDockerPort{
		{IP: "0.0.0.0", PublicPort: 80, PrivatePort: 8080, Type: "tcp"}, {IP: "::", PublicPort: 80, PrivatePort: 8080, Type: "tcp"},
		{IP: "127.0.0.1", PublicPort: 5432, PrivatePort: 5432, Type: "tcp"}, {PrivatePort: 9000, Type: "tcp"}})
	if text != "80->8080/tcp, 127.0.0.1:5432->5432/tcp, 9000/tcp" || len(public) != 1 || public[0] != 80 {
		t.Fatalf("%q %v", text, public)
	}
}

func TestParseCrontabSystemFormat(t *testing.T) {
	jobs := parseCrontab("SHELL=/bin/sh\nMAILTO=a b c d e f g\n17 * * * * root cd / && run\n@daily bob /x y\n", "", "/etc/crontab", true)
	if len(jobs) != 2 || jobs[0].User != "root" || jobs[0].Command != "cd / && run" || jobs[1].User != "bob" || jobs[1].Command != "/x y" {
		t.Fatalf("%+v", jobs)
	}
}
