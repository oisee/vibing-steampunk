//go:build !linux

package osd

// ExposedListeners is not implemented outside Linux.
func ExposedListeners(port int) ([]string, error) { return nil, ErrListenUnknown }
