package collector

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/reynboo/nodos/internal/protocol"
)

const (
	maxKeyFileBytes = 1 << 20
	maxSSHKeys      = 200
)

// sampleSSHKeys lists the public keys that can log in to each account. ok is false when a key file
// exists but cannot be read, because a list with gaps would later look like a new key.
func sampleSSHKeys(passwd string) (keys []protocol.SSHKey, ok bool) {
	ok = true
	seenHome := map[string]bool{}
	for _, line := range strings.Split(passwd, "\n") {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) < 7 || !filepath.IsAbs(f[5]) || seenHome[f[5]] {
			continue
		}
		if shell := filepath.Base(f[6]); shell == "nologin" || shell == "false" {
			continue
		}
		seenHome[f[5]] = true
		for _, name := range []string{"authorized_keys", "authorized_keys2"} {
			path := hostPath(filepath.Join(f[5], ".ssh", name))
			// The account owns this path, so it may be a pipe that would block the agent forever.
			st, err := os.Stat(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil || !st.Mode().IsRegular() {
				ok = false
				continue
			}
			file, err := os.Open(path)
			if err != nil {
				ok = false
				continue
			}
			raw, err := io.ReadAll(io.LimitReader(file, maxKeyFileBytes))
			_ = file.Close()
			if err != nil {
				ok = false
				continue
			}
			for _, k := range parseAuthorizedKeys(raw) {
				k.User = f[0]
				keys = append(keys, k)
			}
		}
	}
	if len(keys) > maxSSHKeys {
		return keys[:maxSSHKeys], false
	}
	return keys, ok
}

// parseAuthorizedKeys returns type, fingerprint and comment of each key. Options may come first on a line
// and may hold spaces in quotes, so it looks for a key type followed by a key of that type.
func parseAuthorizedKeys(raw []byte) []protocol.SSHKey {
	var out []protocol.SSHKey
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), maxKeyFileBytes)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		for i := 0; i+1 < len(f); i++ {
			blob, err := base64.StdEncoding.DecodeString(f[i+1])
			if err != nil || !isKeyBlob(blob, f[i]) {
				continue
			}
			sum := sha256.Sum256(blob)
			comment := strings.Join(f[i+2:], " ")
			if len(comment) > 100 {
				comment = strings.ToValidUTF8(comment[:100], "")
			}
			out = append(out, protocol.SSHKey{Type: f[i], Comment: comment,
				Fingerprint: "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])})
			break
		}
	}
	return out
}

// isKeyBlob checks that a decoded key starts with its own type name, as every SSH public key does.
func isKeyBlob(blob []byte, typ string) bool {
	if len(blob) < 4 {
		return false
	}
	n := binary.BigEndian.Uint32(blob)
	return uint64(n) == uint64(len(typ)) && len(blob) > 4+len(typ) && string(blob[4:4+len(typ)]) == typ
}
