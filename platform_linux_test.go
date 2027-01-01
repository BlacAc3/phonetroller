package main

import (
	"fmt"
	"testing"
)

func TestFirewallCommands(t *testing.T) {
	const tcp = "### tuple ### allow tcp 8765 0.0.0.0/0 any 0.0.0.0/0 in_wlan0\n"
	const udp = "### tuple ### allow udp 67 0.0.0.0/0 any 0.0.0.0/0 in_wlan0\n"
	both := "[[ufw allow in on wlan0 to any port 8765 proto tcp] [ufw allow in on wlan0 to any port 67 proto udp]]"
	for _, c := range []struct{ device, rules, want string }{
		{"wlan0", "", both},
		{"wlan0", tcp, "[[ufw allow in on wlan0 to any port 67 proto udp]]"},
		{"wlan0", tcp + udp, "[]"},
		{"wlan0", "### tuple ### allow any 8765 0.0.0.0/0 any 0.0.0.0/0 in\n" + udp, "[]"},
		{"wlan0", "### tuple ### deny tcp 8765 0.0.0.0/0 any 0.0.0.0/0 in\n### tuple ### allow tcp 8765 0.0.0.0/0 any 0.0.0.0/0 in_eth0\n", both},
		{"wlan0", "### tuple ### allow udp 67 0.0.0.0/0 any 192.168.1.5 in_wlan0\n", both},
		{"", "", "[[ufw allow in to any port 8765 proto tcp]]"},
	} {
		if got := fmt.Sprint(ufwCommands(c.device, 8765, c.rules)); got != c.want {
			t.Errorf("%q: got %s, want %s", c.rules, got, c.want)
		}
	}
}
