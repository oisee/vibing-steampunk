package osd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrChecksum is returned when a download does not match its release .sha256
// or the committed pin, or a staged copy does not match the pin. The file is
// removed and never executed.
var ErrChecksum = errors.New("osd: checksum refused")

// DefaultReleaseBase is where release assets are downloaded from.
const DefaultReleaseBase = "https://github.com/" + Repo + "/releases/download"

// maxAssetBytes caps a download; the osd binary is about 110 MB.
const maxAssetBytes = 1 << 30

// Downloader fetches and verifies a pinned release asset.
type Downloader struct {
	// Base is the release download root; DefaultReleaseBase when empty.
	Base string
	// Client is the HTTP client; a client with a generous timeout when nil.
	Client *http.Client
	// AllowHTTP permits a non-HTTPS Base (tests against httptest only).
	AllowHTTP bool
	// Pin looks up the committed sha256; PinnedSHA256 when nil.
	Pin func(tag, asset string) (string, bool)
}

// Fetch returns the path of a verified cached download of tag/asset in dir,
// and the pinned sha256 it matched. The cache is a source for Stage, never an
// exec path, and is never made executable. An existing copy is re-hashed and
// reused only when it matches the pin. A new download must match both the
// release's own .sha256 and the committed pin; a mismatch is deleted.
func (d Downloader) Fetch(ctx context.Context, tag, asset, dir string) (path, want string, err error) {
	pin := d.Pin
	if pin == nil {
		pin = PinnedSHA256
	}
	want, ok := pin(tag, asset)
	if !ok {
		return "", "", fmt.Errorf("osd: %s/%s has no committed sha256; refusing (pass --binary to run a binary you verified yourself)", tag, asset)
	}
	base := d.Base
	if base == "" {
		base = DefaultReleaseBase
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", "", fmt.Errorf("osd: release base: %w", err)
	}
	if u.Scheme != "https" && !d.AllowHTTP {
		return "", "", fmt.Errorf("osd: refusing non-HTTPS release base %q", base)
	}
	client := d.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Minute}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	dest := filepath.Join(dir, asset)

	if got, err := hashFile(dest); err == nil {
		if got == want {
			return dest, want, nil
		}
		// A stale or tampered copy: drop it and download again.
		if err := os.Remove(dest); err != nil {
			return "", "", err
		}
	}

	assetURL := strings.TrimRight(base, "/") + "/" + url.PathEscape(tag) + "/" + url.PathEscape(asset)
	sumText, err := fetchSmall(ctx, client, assetURL+".sha256")
	if err != nil {
		return "", "", fmt.Errorf("osd: release checksum for %s/%s: %w", tag, asset, err)
	}
	f := strings.Fields(sumText)
	if len(f) == 0 {
		return "", "", fmt.Errorf("%w: empty release .sha256 for %s", ErrChecksum, asset)
	}
	releaseSum := strings.ToLower(f[0])

	tmp, err := os.CreateTemp(dir, asset+".part-*")
	if err != nil {
		return "", "", err
	}
	tmpName := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpName)
		}
	}()
	got, err := download(ctx, client, assetURL, tmp)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", "", fmt.Errorf("osd: download %s: %w", asset, err)
	}
	if got != releaseSum {
		return "", "", fmt.Errorf("%w: %s does not match its release .sha256 (%s != %s)", ErrChecksum, asset, got, releaseSum)
	}
	if got != want {
		return "", "", fmt.Errorf("%w: %s does not match the committed sha256 for %s (%s != %s)", ErrChecksum, asset, tag, got, want)
	}
	if err := os.Rename(tmpName, dest); err != nil {
		return "", "", err
	}
	keep = true
	return dest, want, nil
}

// Stage copies src into a fresh 0700 directory under parent (one per run),
// into a file created with O_EXCL and mode 0700, hashing the bytes as they
// are written. With want set, a copy that does not hash to want is removed
// with its directory. The returned path is the one to execute, at once: the
// hash is of the bytes in that very file, in a directory only vsp's user can
// write.
func Stage(src, want, parent string) (execPath, sum string, err error) {
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", "", err
	}
	// Unique per up: the time and vsp's PID in the name, plus MkdirTemp's
	// random suffix, which also fails rather than reuse an existing name.
	runDir, err := os.MkdirTemp(parent, fmt.Sprintf("run-%d-%d-", time.Now().UnixNano(), os.Getpid()))
	if err != nil {
		return "", "", err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(runDir)
		}
	}()
	if err := os.Chmod(runDir, 0o700); err != nil {
		return "", "", err
	}
	in, err := os.Open(src)
	if err != nil {
		return "", "", err
	}
	defer in.Close()
	dst := filepath.Join(runDir, filepath.Base(src))
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return "", "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", "", err
	}
	sum = hex.EncodeToString(h.Sum(nil))
	if want != "" && sum != want {
		return "", "", fmt.Errorf("%w: %s hashes to %s, not the pinned %s", ErrChecksum, src, sum, want)
	}
	ok = true
	return dst, sum, nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func get(ctx context.Context, client *http.Client, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "vsp-osd")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", u, resp.Status)
	}
	return resp, nil
}

func fetchSmall(ctx context.Context, client *http.Client, u string) (string, error) {
	resp, err := get(ctx, client, u)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return string(b), err
}

func download(ctx context.Context, client *http.Client, u string, w io.Writer) (string, error) {
	resp, err := get(ctx, client, u)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(resp.Body, maxAssetBytes+1))
	if err != nil {
		return "", err
	}
	if n > maxAssetBytes {
		return "", fmt.Errorf("asset larger than %d bytes", maxAssetBytes)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
