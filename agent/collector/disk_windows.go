//go:build windows

package collector

// readRootDisk is unsupported on Windows: nodos-agent targets Linux hosts and this
// stub only keeps `go vet ./...` and `go test ./...` working on Windows dev machines.
func readRootDisk() (used, total uint64) { return 0, 0 }
