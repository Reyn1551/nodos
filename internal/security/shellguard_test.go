package security

import "testing"

func TestValidateSafeShellCommand(t *testing.T) {
	allowed := []string{
		"ls -la",
		"df -h",
		"uptime",
		"free -m",
		"docker ps -a",
		"docker logs --tail 50 nodos-control-plane",
		"systemctl status nodos-agent",
		"systemctl restart nginx",
		"journalctl -u nodos-agent -n 50 --no-pager",
		"cat /etc/os-release | grep PRETTY_NAME",
		"rm -f /tmp/nodos-test.log",
		"ps aux | head -n 20",
		"ss -tlnp",
	}
	for _, cmd := range allowed {
		if err := ValidateSafeShellCommand(cmd); err != nil {
			t.Fatalf("expected safe command %q to be allowed, got error: %v", cmd, err)
		}
	}

	blocked := []string{
		"",
		"reboot",
		"sudo reboot",
		"/sbin/shutdown -h now",
		"echo ok && poweroff",
		"ls; halt",
		"systemctl reboot",
		"systemctl poweroff",
		"systemctl halt",
		"init 0",
		"telinit 6",
		"rm -rf /",
		"rm -rf /*",
		"sudo rm -rf /etc",
		"rm -rf /var/log/..",
		"rm --no-preserve-root -rf /tmp/foo",
		"mkfs.ext4 /dev/sda1",
		"dd if=/dev/zero of=/dev/sda bs=1M",
		"wipefs -a /dev/vda",
		"fdisk /dev/sda",
		"shred -u /etc/passwd",
		"chmod -R 777 /",
		"chown -R nobody /etc",
		"kill -9 1",
		"kill -15 -1",
		":(){ :|:& };:",
		"echo $(reboot)",
		"echo `poweroff`",
		"bash -c 'shutdown -r now'",
		"echo b > /proc/sysrq-trigger",
		"cat /dev/zero > /dev/sda",
		"find / -delete",
	}
	for _, cmd := range blocked {
		if err := ValidateSafeShellCommand(cmd); err == nil {
			t.Fatalf("expected destructive/power command %q to be blocked, but it passed", cmd)
		}
	}
}
