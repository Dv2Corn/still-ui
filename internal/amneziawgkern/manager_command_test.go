package amneziawgkern

import (
	"slices"
	"strings"
	"testing"
)

func TestKernelCommandAcceptsManagerOperations(t *testing.T) {
	// Inspect argv only. No system utilities are available or executed.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("XUI_DB_FOLDER", t.TempDir()+"/panel data")
	const dev = "xui-awg42"
	conf := ConfPathIn(defaultConfDir(), dev)
	commands := [][]string{
		{"modprobe", "amneziawg"},
		{"modprobe", "--dry-run", "--quiet", "amneziawg"},
		{"nft", "-f", "-"},
		{"ip", "link", "add", "dev", dev, "type", "amneziawg"},
		{"ip", "-4", "address", "add", "10.8.1.1/24", "dev", dev},
		{"ip", "link", "set", "dev", dev, "mtu", "1380", "up"},
		{"ip", "link", "del", "dev", dev},
		{"awg", "setconf", dev, conf},
		{"awg", "syncconf", dev, conf},
		{"awg", "show", dev, "public-key"},
		{"awg", "show", dev, "peers"},
		{"awg", "show", dev, "dump"},
		{"iptables", "-w", "5", "-S", "FORWARD"},
		{
			"iptables", "-w", "5", "-D", "FORWARD", "-i", "eth0:0", "-o", dev,
			"-m", "comment", "--comment", "3x-ui:xui-awg42", "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "ACCEPT",
		},
	}
	for _, rule := range (forwardRules{tunnel: dev, egress: "br-lan.42"}).rules() {
		commands = append(commands,
			append([]string{"iptables", "-w", "5", "-I", "FORWARD", "1"}, rule...),
			append([]string{"iptables", "-w", "5", "-D", "FORWARD"}, rule...))
	}
	for _, want := range commands {
		cmd, err := kernelCommand(t.Context(), want[0], want[1:])
		if err != nil || !slices.Equal(cmd.Args, want) {
			t.Errorf("command %q was rejected or changed: %v", want, err)
		}
	}
}

func TestKernelCommandRejectsUnexpectedOperands(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, raw := range []string{
		"unknown",
		"/usr/bin/ip link del dev xui-awg42",
		"modprobe other",
		"nft -f other",
		"ip link del dev eth0",
		"ip link add dev xui-awg42 type other",
		"ip -4 address add ::1/128 dev xui-awg42",
		"ip -4 address add --help dev xui-awg42",
		"ip link set dev xui-awg42 mtu 0 up",
		"ip link set dev xui-awg42 mtu 65536 up",
		"ip link set dev xui-awg42 mtu 1400 down",
		"awg show --help dump",
		"awg show xui-awg42 private-key",
		"awg setconf xui-awg42 /unexpected/xui-awg42.conf",
		"iptables -w 5 -S INPUT",
		"iptables -w 5 -I FORWARD 1 -i xui-awg42 -o eth0; -m comment --comment 3x-ui:xui-awg42 -j ACCEPT",
		"iptables -w 5 -I FORWARD 1 -i xui-awg42 -o eth0 -m comment --comment 3x-ui:xui-awg41 -j ACCEPT",
		"iptables -w 5 -D FORWARD -i xui-awg42 -o eth0 -m comment --comment 3x-ui:xui-awg42 -j DROP",
	} {
		args := strings.Fields(raw)
		if cmd, err := kernelCommand(t.Context(), args[0], args[1:]); cmd != nil || err == nil {
			t.Errorf("accepted unexpected command %q", raw)
		}
	}
}
