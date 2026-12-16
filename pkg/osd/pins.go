// Package osd runs open-steamgate (OSD, github.com/oisee/open-steamgate, MIT)
// as a local sidecar: a single release binary that serves ADT on
// http://localhost:<port> with SID OSD, client 001 and any user.
//
// It ports .github/ci/osd-up.sh to Go: a pinned release, a two-checksum
// verdict before anything runs, and isolation (own XDG_DATA_HOME, HOME and
// database per instance, an allowlisted environment, loopback bind).
package osd

import (
	_ "embed"
	"fmt"
	"strings"
)

// The sidecar's own pin, independent of CI's .github/ci/osd.* (CI may test an
// older or newer release). TestEveryAssetIsPinned requires a line for every
// platform asset of the pinned tag.
var (
	//go:embed pins/osd.version
	pinnedVersion string
	//go:embed pins/osd.sha256
	pinnedSums string
)

// Repo is the GitHub repository OSD is released from.
const Repo = "oisee/open-steamgate"

// PinnedTag is the release tag vsp runs by default.
func PinnedTag() string { return strings.TrimSpace(pinnedVersion) }

// PinnedSHA256 returns the committed sha256 for tag/asset, if any.
func PinnedSHA256(tag, asset string) (string, bool) {
	return lookupPin(pinnedSums, tag, asset)
}

func lookupPin(sums, tag, asset string) (string, bool) {
	key := tag + "/" + asset
	for _, line := range strings.Split(sums, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == key {
			return strings.ToLower(f[0]), true
		}
	}
	return "", false
}

// AssetName is the release asset for a platform, as osd-up.sh names it.
func AssetName(goos, goarch string) (string, error) {
	switch goos + "/" + goarch {
	case "linux/amd64":
		return "osd-linux-x64", nil
	case "linux/arm64":
		return "osd-linux-arm64", nil
	case "darwin/arm64":
		return "osd-darwin-arm64", nil
	case "windows/amd64":
		return "osd-windows-x64.exe", nil
	}
	return "", fmt.Errorf("osd: no OSD release asset for %s/%s (use --binary)", goos, goarch)
}
