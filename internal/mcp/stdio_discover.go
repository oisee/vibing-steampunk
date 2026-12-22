package mcp

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"sync"

	"github.com/mark3labs/mcp-go/mcp"
)

// stdio answers server/discover for legacy-era clients.
//
// Some MCP hosts health-check a stdio server with server/discover right after
// connecting. mcp-go gates that method on the 2026-07-28 ("modern") request
// era, so on stdio -- a session transport that serves the initialize
// handshake -- every such probe is answered with METHOD_NOT_FOUND (-32601).
// A host that treats the failed discovery as a dead server then cycles on
// connect / health-check timeout / disconnect forever, even though
// initialize and tools/list work fine.
//
// The bridge sits between mcp-go's stdio writer and the process stdout. Every
// byte mcp-go writes passes through it (its own mutex serializes the line
// reassembly against mcp-go's concurrent writes), so the substitution cannot
// interleave half a line into another response. A -32601 error whose message
// names server/discover is replaced with a discovery document advertising the
// protocol versions a session transport can actually serve -- the legacy
// revisions, so a modern-era client negotiates down. Everything else passes
// through untouched, and the read path is never modified.
//
// The clean fix is in mcp-go itself: serve discovery on session transports
// and let the transport advertise its supported versions
// (ProtocolVersionSupporter). Until then, this keeps stdio hosts that probe
// with server/discover working.

// discoverGateMarker is the unique tail of the METHOD_NOT_FOUND message the
// modern gate produces for server/discover.
const discoverGateMarker = `"server/discover" requires protocol version`

// stdioSupportedVersions lists the MCP protocol revisions a session transport
// (initialize handshake) can serve, newest first: mcp.ValidProtocolVersions
// minus the modern era.
var stdioSupportedVersions = []string{
	mcp.ProtocolVersion20251125,
	mcp.ProtocolVersion20250618,
	mcp.ProtocolVersion20250326,
	mcp.ProtocolVersion20241105,
}

// discoverBridge is a line-oriented writer that rewrites the modern gate's
// server/discover rejection into a discovery document.
type discoverBridge struct {
	mu  sync.Mutex // serializes this bridge's writes with the wrapped writer's users
	w   io.Writer
	buf []byte
}

// newDiscoverBridge wraps out so server/discover rejections become discovery
// documents. All writes mcp-go makes to out go through the bridge.
func newDiscoverBridge(out io.Writer) *discoverBridge {
	return &discoverBridge{w: out}
}

// Write buffers, splits into lines, and rewrites complete lines.
func (b *discoverBridge) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	for {
		i := bytes.IndexByte(b.buf, '\n')
		if i < 0 {
			break
		}
		line := append([]byte(nil), b.buf[:i]...)
		b.buf = append(b.buf[:0], b.buf[i+1:]...)
		if _, err := b.w.Write(append(rewriteDiscoverRejection(line), '\n')); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// rewriteDiscoverRejection returns the line unchanged unless it is the
// modern gate's METHOD_NOT_FOUND for server/discover, in which case it
// becomes the JSON-RPC result mcp-go would have produced for a modern caller.
func rewriteDiscoverRejection(line []byte) []byte {
	var probe struct {
		ID    any `json:"id"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(line, &probe); err != nil || probe.Error == nil {
		return line
	}
	if probe.Error.Code != mcp.METHOD_NOT_FOUND ||
		!strings.Contains(probe.Error.Message, discoverGateMarker) {
		return line
	}

	result := mcp.DiscoverResult{
		SupportedVersions: stdioSupportedVersions,
		// A discovery preview only: the authoritative capabilities are the
		// ones the initialize handshake returns for the negotiated version.
		Capabilities: mcp.ServerCapabilities{
			Tools: &struct {
				ListChanged bool `json:"listChanged,omitempty"`
			}{ListChanged: true},
		},
	}
	response := struct {
		JSONRPC string             `json:"jsonrpc"`
		ID      any                `json:"id"`
		Result  mcp.DiscoverResult `json:"result"`
	}{
		JSONRPC: mcp.JSONRPC_VERSION,
		ID:      probe.ID,
		Result:  result,
	}
	out, err := json.Marshal(response)
	if err != nil {
		return line
	}
	return out
}
