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
