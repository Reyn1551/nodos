package security

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

var (
	reForkBomb        = regexp.MustCompile(`:\(\)\s*\{`)
	reRawBlockDevSink = regexp.MustCompile(`(^|[^0-9])(>>?|tee\s+(-a\s+)?)\s*/dev/(sd[a-z0-9]*|vd[a-z0-9]*|xvd[a-z0-9]*|hd[a-z0-9]*|nvme[0-9a-z]*|loop[0-9]*|mapper/[^\s]+|md[0-9]*|disk/[^\s]+)`)
	reSysrqWrite      = regexp.MustCompile(`(>>?|tee\s+(-a\s+)?)\s*/proc/sysrq-trigger`)
)

var blockedPowerAndDiskCmds = map[string]string{
	"shutdown":   "server shutdown is not permitted in web terminal",
	"reboot":     "server reboot is not permitted in web terminal",
	"poweroff":   "server poweroff is not permitted in web terminal",
	"halt":       "server halt is not permitted in web terminal",
	"kexec":      "kexec is not permitted in web terminal",
	"mkfs":       "filesystem formatting is not permitted in web terminal",
	"mke2fs":     "filesystem formatting is not permitted in web terminal",
	"wipefs":     "disk signature wiping is not permitted in web terminal",
	"fdisk":      "disk partitioning is not permitted in web terminal",
	"cfdisk":     "disk partitioning is not permitted in web terminal",
	"sfdisk":     "disk partitioning is not permitted in web terminal",
	"parted":     "disk partitioning is not permitted in web terminal",
	"gdisk":      "disk partitioning is not permitted in web terminal",
	"sgdisk":     "disk partitioning is not permitted in web terminal",
	"shred":      "destructive file shredding is not permitted in web terminal",
	"blkdiscard": "block device discard is not permitted in web terminal",
	"badblocks":  "destructive block device operation is not permitted in web terminal",
	"lvremove":   "LVM volume removal is not permitted in web terminal",
	"vgremove":   "LVM volume group removal is not permitted in web terminal",
	"pvremove":   "LVM physical volume removal is not permitted in web terminal",
}

var criticalSystemDirs = map[string]bool{
	"/":      true,
	"/bin":   true,
	"/boot":  true,
	"/dev":   true,
	"/etc":   true,
	"/home":  true,
	"/lib":   true,
	"/lib32": true,
	"/lib64": true,
	"/opt":   true,
	"/proc":  true,
	"/root":  true,
	"/run":   true,
	"/sbin":  true,
	"/srv":   true,
	"/sys":   true,
	"/usr":   true,
	"/var":   true,
}

// ValidateSafeShellCommand ensures a web terminal command is non-destructive and cannot shut down or reboot the host.
func ValidateSafeShellCommand(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 2048 {
		return errors.New("command must be between 1 and 2048 characters")
	}
	if strings.ContainsRune(trimmed, '\x00') {
		return errors.New("command contains invalid null byte")
	}
	return validateShellSnippet(trimmed, 0)
}

func validateShellSnippet(snippet string, depth int) error {
	if depth > 4 {
		return errors.New("command nesting depth exceeded")
	}
	if reForkBomb.MatchString(snippet) {
		return errors.New("fork bomb pattern is blocked")
	}
	if reRawBlockDevSink.MatchString(snippet) {
		return errors.New("writing directly to raw block devices is blocked")
	}
	if reSysrqWrite.MatchString(snippet) || strings.Contains(snippet, "/proc/sysrq-trigger") {
		return errors.New("sysrq-trigger access is blocked")
	}

	segments, nested := splitShellSegments(snippet)
	for _, sub := range nested {
		if err := validateShellSnippet(sub, depth+1); err != nil {
			return err
		}
	}
	for _, seg := range segments {
		if err := validateSegment(seg, depth); err != nil {
			return err
		}
	}
	return nil
}

func validateSegment(seg string, depth int) error {
	tokens := tokenizeShell(seg)
	if len(tokens) == 0 {
		return nil
	}

	idx := unwrapCommandPrefixes(tokens)
	if idx >= len(tokens) {
		return nil
	}

	cmd := strings.ToLower(path.Base(tokens[idx]))
	args := tokens[idx+1:]

	if reason, blocked := blockedPowerAndDiskCmds[cmd]; blocked {
		return errors.New(reason)
	}
	if strings.HasPrefix(cmd, "mkfs.") {
		return errors.New("filesystem formatting is not permitted in web terminal")
	}

	switch cmd {
	case "init", "telinit":
		for _, a := range args {
			if a == "0" || a == "1" || a == "6" || strings.EqualFold(a, "s") {
				return fmt.Errorf("runlevel change %q is not permitted in web terminal", a)
			}
		}
	case "systemctl":
		for _, a := range args {
			if strings.HasPrefix(a, "-") {
				continue
			}
			switch strings.ToLower(a) {
			case "poweroff", "reboot", "halt", "kexec", "hibernate", "suspend", "hybrid-sleep", "suspend-then-hibernate", "rescue", "emergency":
				return fmt.Errorf("systemctl %s is not permitted in web terminal", a)
			}
		}
	case "zpool", "zfs":
		for _, a := range args {
			if strings.EqualFold(a, "destroy") {
				return fmt.Errorf("%s destroy is not permitted in web terminal", cmd)
			}
		}
	case "dd":
		for _, a := range args {
			if strings.HasPrefix(strings.ToLower(a), "of=") {
				target := strings.TrimPrefix(a[3:], "\"")
				target = strings.TrimSuffix(target, "\"")
				if isRawBlockDevicePath(target) || isCriticalPath(target) {
					return fmt.Errorf("dd write to %s is not permitted in web terminal", target)
				}
			}
		}
	case "kill", "killall", "pkill":
		for _, a := range args {
			if strings.HasPrefix(a, "-") && a != "-1" {
				continue
			}
			low := strings.ToLower(a)
			if low == "1" || low == "-1" || low == "0" || low == "init" || low == "systemd" || low == "nodos-agent" {
				return fmt.Errorf("%s targeting %s is not permitted in web terminal", cmd, a)
			}
		}
	case "rm":
		for _, a := range args {
			if a == "--no-preserve-root" {
				return errors.New("rm --no-preserve-root is not permitted in web terminal")
			}
			if strings.HasPrefix(a, "-") {
				continue
			}
			if isCriticalRMTarget(a) {
				return fmt.Errorf("destructive rm on %q is not permitted in web terminal", a)
			}
		}
	case "chmod", "chown":
		recursive := false
		for _, a := range args {
			if a == "--recursive" || (strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsRune(a, 'R')) {
				recursive = true
				continue
			}
			if recursive && !strings.HasPrefix(a, "-") && isCriticalRMTarget(a) {
				return fmt.Errorf("recursive %s on %q is not permitted in web terminal", cmd, a)
			}
		}
	case "mv":
		for _, a := range args {
			if strings.HasPrefix(a, "-") {
				continue
			}
			if isCriticalRMTarget(a) {
				return fmt.Errorf("moving system path %q is not permitted in web terminal", a)
			}
		}
	case "find":
		hasDelete := false
		hasCriticalRoot := false
		for _, a := range args {
			if a == "-delete" {
				hasDelete = true
			} else if !strings.HasPrefix(a, "-") && isCriticalRMTarget(a) {
				hasCriticalRoot = true
			}
		}
		if hasDelete && hasCriticalRoot {
			return errors.New("find -delete on system root is not permitted in web terminal")
		}
	case "sh", "bash", "dash", "ash", "zsh":
		for i := 0; i < len(args)-1; i++ {
			if args[i] == "-c" || args[i] == "-lc" || args[i] == "-ec" {
				if err := validateShellSnippet(args[i+1], depth+1); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func unwrapCommandPrefixes(tokens []string) int {
	i := 0
	for i < len(tokens) {
		t := tokens[i]
		if isEnvAssignment(t) {
			i++
			continue
		}
		base := strings.ToLower(path.Base(t))
		switch base {
		case "sudo":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				if (tokens[i] == "-u" || tokens[i] == "-g") && i+1 < len(tokens) {
					i += 2
				} else {
					i++
				}
			}
		case "env":
			i++
			for i < len(tokens) && (strings.HasPrefix(tokens[i], "-") || isEnvAssignment(tokens[i])) {
				i++
			}
		case "command", "nohup", "busybox", "time", "strace":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				i++
			}
		case "nice", "ionice":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				if (tokens[i] == "-n" || tokens[i] == "-c") && i+1 < len(tokens) {
					i += 2
				} else {
					i++
				}
			}
		case "timeout":
			i++
			for i < len(tokens) && strings.HasPrefix(tokens[i], "-") {
				i++
			}
			if i < len(tokens) {
				i++ // skip duration argument
			}
		default:
			return i
		}
	}
	return i
}

func isEnvAssignment(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	name := tok[:eq]
	for _, r := range name {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_') {
			return false
		}
	}
	return true
}

func isRawBlockDevicePath(p string) bool {
	low := strings.ToLower(strings.TrimSpace(p))
	for _, prefix := range []string{"/dev/sd", "/dev/vd", "/dev/xvd", "/dev/hd", "/dev/nvme", "/dev/loop", "/dev/mapper/", "/dev/md", "/dev/disk/"} {
		if strings.HasPrefix(low, prefix) {
			return true
		}
	}
	return false
}

func isCriticalPath(p string) bool {
	cleaned := strings.TrimSpace(p)
	if cleaned == "" {
		return false
	}
	cleaned = path.Clean(cleaned)
	return criticalSystemDirs[cleaned]
}

func isCriticalRMTarget(p string) bool {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return false
	}
	switch trimmed {
	case "/", "/*", "/.*", "~", "~/", "$HOME", "${HOME}", ".", "./", "..", "../", "*":
		return true
	}
	if strings.HasSuffix(trimmed, "/*") {
		parent := path.Clean(strings.TrimSuffix(trimmed, "/*"))
		if criticalSystemDirs[parent] {
			return true
		}
	}
	return isCriticalPath(trimmed)
}

func splitShellSegments(s string) (segments []string, nested []string) {
	var cur strings.Builder
	var inSingle, inDouble, escaped bool

	flush := func() {
		if seg := strings.TrimSpace(cur.String()); seg != "" {
			segments = append(segments, seg)
		}
		cur.Reset()
	}

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' && !inSingle {
			cur.WriteByte(ch)
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			cur.WriteByte(ch)
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			cur.WriteByte(ch)
			continue
		}
		if !inSingle {
			if ch == '$' && i+1 < len(s) && s[i+1] == '(' {
				end := findMatchingParen(s, i+2)
				if end > i+2 {
					nested = append(nested, s[i+2:end])
					i = end
					continue
				}
			}
			if ch == '`' {
				end := strings.IndexByte(s[i+1:], '`')
				if end >= 0 {
					nested = append(nested, s[i+1:i+1+end])
					i = i + 1 + end
					continue
				}
			}
		}
		if !inSingle && !inDouble {
			if ch == ';' || ch == '\n' {
				flush()
				continue
			}
			if ch == '&' || ch == '|' {
				if i+1 < len(s) && s[i+1] == ch {
					i++
				}
				flush()
				continue
			}
		}
		cur.WriteByte(ch)
	}
	flush()
	return segments, nested
}

func findMatchingParen(s string, start int) int {
	depth := 1
	inSingle := false
	inDouble := false
	escaped := false
	for i := start; i < len(s); i++ {
		ch := s[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && !inSingle {
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if !inSingle && !inDouble {
			if ch == '(' {
				depth++
			} else if ch == ')' {
				depth--
				if depth == 0 {
					return i
				}
			}
		}
	}
	return -1
}

func tokenizeShell(s string) []string {
	var tokens []string
	var cur strings.Builder
	var inSingle, inDouble, escaped bool
	hasToken := false

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			hasToken = true
			continue
		}
		if ch == '\\' && !inSingle {
			escaped = true
			hasToken = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			hasToken = true
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			hasToken = true
			continue
		}
		if !inSingle && !inDouble && (ch == ' ' || ch == '\t' || ch == '\r') {
			if hasToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasToken = false
			}
			continue
		}
		cur.WriteByte(ch)
		hasToken = true
	}
	if hasToken {
		tokens = append(tokens, cur.String())
	}
	return tokens
}
