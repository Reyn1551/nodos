package collector

import (
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestListContainersInspectAndRates(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "docker.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/containers/json":
			fmt.Fprint(w, `[{"Id":"abcdef1234567890","Names":["/web"],"State":"running","Ports":[{"IP":"0.0.0.0","PrivatePort":5432,"PublicPort":5432,"Type":"tcp"}]}]`)
		case strings.HasSuffix(r.URL.Path, "/stats"):
			calls++
			fmt.Fprintf(w, `{"cpu_stats":{"cpu_usage":{"total_usage":%d},"system_cpu_usage":%d,"online_cpus":2},"memory_stats":{"usage":104857600,"stats":{"inactive_file":52428800}},"networks":{"eth0":{"rx_bytes":%d,"tx_bytes":1}}}`,
				calls*100, calls*1000, calls*1000000)
		default:
			fmt.Fprint(w, `{"RestartCount":7,"State":{"OOMKilled":true},"HostConfig":{"Memory":268435456,"Privileged":true,"CapAdd":["SYS_ADMIN"]},"Mounts":[{"Source":"/var/run/docker.sock"}]}`)
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	d := NewDockerCollector(sock)
	first, state := d.ListContainers(t.Context())
	if state != "healthy" || len(first) != 1 {
		t.Fatalf("%s %+v", state, first)
	}
	c := first[0]
	if c.Restarts != 7 || c.MemLimit != 256 || c.MemUsedMB != 50 || c.CPUPct != 0 {
		t.Fatalf("first sample: %+v", c)
	}
	s := c.Security
	if s == nil || !s.Privileged || !s.OOMKilled || !s.DockerSock || len(s.CapAdd) != 1 || len(s.PublicPorts) != 1 {
		t.Fatalf("security: %+v", s)
	}
	second, _ := d.ListContainers(t.Context())
	// 100 of 1000 ticks on two CPUs is 20% of one CPU.
	if second[0].CPUPct != 20 || second[0].NetRxBps <= 0 || second[0].NetTxBps != 0 {
		t.Fatalf("second sample: %+v", second[0])
	}
}
