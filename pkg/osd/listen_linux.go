package osd

import "os"

// ExposedListeners returns the non-loopback addresses something listens on
// at port, read from /proc/net/tcp and /proc/net/tcp6.
func ExposedListeners(port int) ([]string, error) {
	var ips []string
	read := false
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		read = true
		ips = append(ips, nonLoopback(parseProcNet(string(b), port))...)
	}
	if !read {
		return nil, ErrListenUnknown
	}
	return ips, nil
}
