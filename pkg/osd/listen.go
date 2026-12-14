package osd

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"strconv"
	"strings"
)

// ErrListenUnknown means this platform offers no cheap way to list listening
// sockets; the bind cannot be checked.
var ErrListenUnknown = errors.New("osd: cannot list listening sockets on this platform")

// parseProcNet returns the local addresses in LISTEN state on port, from the
// text of /proc/net/tcp or /proc/net/tcp6.
func parseProcNet(text string, port int) []net.IP {
	var out []net.IP
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[3] != "0A" { // 0A = TCP_LISTEN
			continue
		}
		addr, p, ok := strings.Cut(f[1], ":")
		if !ok {
			continue
		}
		pn, err := strconv.ParseUint(p, 16, 16)
		if err != nil || int(pn) != port {
			continue
		}
		raw, err := hex.DecodeString(addr)
		if err != nil || (len(raw) != 4 && len(raw) != 16) {
			continue
		}
		// The kernel prints each 32-bit word in host (little-endian) order.
		ip := make(net.IP, len(raw))
		for w := 0; w < len(raw); w += 4 {
			binary.BigEndian.PutUint32(ip[w:], binary.LittleEndian.Uint32(raw[w:]))
		}
		out = append(out, ip)
	}
	return out
}

// nonLoopback keeps the addresses that are reachable from outside the host.
func nonLoopback(ips []net.IP) []string {
	var out []string
	for _, ip := range ips {
		if !ip.IsLoopback() {
			out = append(out, ip.String())
		}
	}
	return out
}
