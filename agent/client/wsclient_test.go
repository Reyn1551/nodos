package client

import "testing"

func TestStripSudoPrefix(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		isRoot bool
		want   string
	}{
		{name: "root plain sudo", in: "sudo whoami", isRoot: true, want: "whoami"},
		{name: "root sudo -n", in: "sudo -n df -h", isRoot: true, want: "df -h"},
		{name: "root sudo -E -n preserve spacing", in: `sudo -E -n echo "a   b"`, isRoot: true, want: `echo "a   b"`},
		{name: "root sudo -u kept", in: "sudo -u postgres psql", isRoot: true, want: "sudo -u postgres psql"},
		{name: "root non-sudo untouched", in: "docker ps -a", isRoot: true, want: "docker ps -a"},
		{name: "non-root keeps sudo", in: "sudo docker ps", isRoot: false, want: "sudo docker ps"},
	}

	for _, tc := range cases {
		if got := stripSudoPrefix(tc.in, tc.isRoot); got != tc.want {
			t.Fatalf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestExtractSystemdUnitAndProtection(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "cgroup v2 system service",
			raw:  "0::/system.slice/harvester.service\n",
			want: "harvester.service",
		},
		{
			name: "user session process returns empty",
			raw:  "0::/user.slice/user-1000.slice/session-12.scope\n",
			want: "",
		},
		{
			name: "docker container returns empty",
			raw:  "0::/system.slice/docker-abc123.scope\n",
			want: "",
		},
	}
	for _, tc := range cases {
		if got := extractSystemdUnitFromCgroup(tc.raw); got != tc.want {
			t.Fatalf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}

	if !isProtectedProcess("nodos-agent") || !isProtectedProcess("sshd") || isProtectedProcess("python3") {
		t.Fatal("expected nodos-agent and sshd to be protected, and python3 to be stoppable")
	}
	if !isProtectedSystemdUnit("nodos-agent.service") || !isProtectedSystemdUnit("cloudflared.service") || isProtectedSystemdUnit("harvester.service") {
		t.Fatal("expected core units to be protected, and harvester.service to be stoppable")
	}
}
