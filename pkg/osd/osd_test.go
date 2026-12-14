package osd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPinsMatchCI(t *testing.T) {
	for _, f := range []struct{ ci, embedded string }{
		{"osd.version", pinnedVersion},
		{"osd.sha256", pinnedSums},
	} {
		b, err := os.ReadFile(filepath.Join("..", "..", ".github", "ci", f.ci))
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != f.embedded {
			t.Errorf("pkg/osd/pins/%s drifted from .github/ci/%s: copy it again", f.ci, f.ci)
		}
	}
}

func TestEveryAssetIsPinned(t *testing.T) {
	tag := PinnedTag()
	if tag == "" {
		t.Fatal("no pinned tag")
	}
	for _, p := range [][2]string{{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "arm64"}, {"windows", "amd64"}} {
		asset, err := AssetName(p[0], p[1])
		if err != nil {
			t.Fatal(err)
		}
		sum, ok := PinnedSHA256(tag, asset)
		if !ok || len(sum) != 64 {
			t.Errorf("%s/%s: no 64-hex pin for %s (%q)", p[0], p[1], asset, sum)
		}
	}
	if _, err := AssetName("freebsd", "amd64"); err == nil {
		t.Error("freebsd/amd64 should have no asset")
	}
	if _, ok := PinnedSHA256(tag, "osd-plan9-mips"); ok {
		t.Error("unknown asset must not be pinned")
	}
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// releaseServer serves tag/asset and tag/asset.sha256.
func releaseServer(t *testing.T, body []byte, releaseSum string, hits *atomic.Int32) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			hits.Add(1)
		}
		switch r.URL.Path {
		case "/v1/osd-test":
			_, _ = w.Write(body)
		case "/v1/osd-test.sha256":
			_, _ = w.Write([]byte(releaseSum + "  osd-test\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func pinOf(s string) func(string, string) (string, bool) {
	return func(tag, asset string) (string, bool) { return s, s != "" }
}

func assertNothingExecutable(t *testing.T, dir string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		fi, err := e.Info()
		if err != nil {
			continue
		}
		if runtime.GOOS != "windows" && fi.Mode()&0o111 != 0 {
			t.Errorf("%s was made executable", e.Name())
		}
		if e.Name() == "osd-test" {
			t.Errorf("refused asset left at %s", e.Name())
		}
	}
}

func TestFetchVerified(t *testing.T) {
	body := []byte("#!/bin/sh\necho osd\n")
	srv := releaseServer(t, body, sum(body), nil)
	dir := t.TempDir()
	d := Downloader{Base: srv.URL, AllowHTTP: true, Pin: pinOf(sum(body))}
	path, err := d.Fetch(context.Background(), "v1", "osd-test", dir)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode()&0o100 == 0 {
		t.Errorf("verified binary not executable: %v", fi.Mode())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temp files left: %v", entries)
	}
}

func TestFetchRefusesChecksumMismatch(t *testing.T) {
	body := []byte("the real binary")
	evil := []byte("a swapped binary")
	cases := []struct {
		name       string
		served     []byte
		releaseSum string
		pin        string
	}{
		{"release sha differs", body, sum(evil), sum(body)},
		{"pin differs, release agrees with the swap", evil, sum(evil), sum(body)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := releaseServer(t, c.served, c.releaseSum, nil)
			dir := t.TempDir()
			_, err := Downloader{Base: srv.URL, AllowHTTP: true, Pin: pinOf(c.pin)}.Fetch(context.Background(), "v1", "osd-test", dir)
			if !errors.Is(err, ErrChecksum) {
				t.Fatalf("want ErrChecksum, got %v", err)
			}
			assertNothingExecutable(t, dir)
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("files left behind: %v", entries)
			}
		})
	}
}

func TestFetchRefusesUnpinnedAndHTTP(t *testing.T) {
	body := []byte("x")
	srv := releaseServer(t, body, sum(body), nil)
	if _, err := (Downloader{Base: srv.URL, AllowHTTP: true, Pin: pinOf("")}).Fetch(context.Background(), "v1", "osd-test", t.TempDir()); err == nil || !strings.Contains(err.Error(), "no committed sha256") {
		t.Errorf("unpinned: %v", err)
	}
	if _, err := (Downloader{Base: srv.URL, Pin: pinOf(sum(body))}).Fetch(context.Background(), "v1", "osd-test", t.TempDir()); err == nil || !strings.Contains(err.Error(), "non-HTTPS") {
		t.Errorf("plain http: %v", err)
	}
}

func TestFetchReusesOnlyAVerifiedCopy(t *testing.T) {
	body := []byte("good")
	var hits atomic.Int32
	srv := releaseServer(t, body, sum(body), &hits)
	dir := t.TempDir()
	d := Downloader{Base: srv.URL, AllowHTTP: true, Pin: pinOf(sum(body))}
	if _, err := d.Fetch(context.Background(), "v1", "osd-test", dir); err != nil {
		t.Fatal(err)
	}
	n := hits.Load()
	if _, err := d.Fetch(context.Background(), "v1", "osd-test", dir); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != n {
		t.Error("a verified cached copy was downloaded again")
	}
	// Tamper with the cached copy: it must be replaced, not run.
	if err := os.WriteFile(filepath.Join(dir, "osd-test"), []byte("tampered"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := d.Fetch(context.Background(), "v1", "osd-test", dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "good" {
		t.Errorf("tampered copy kept: %q", b)
	}
}

func TestWipeGuard(t *testing.T) {
	root := t.TempDir()
	bad := []string{
		root,
		filepath.Join(root, "instances"),
		filepath.Join(root, "instances", "a", "b"),
		filepath.Join(root, "other"),
		filepath.Join(root, "instances", ".."),
		filepath.Dir(root),
		"relative/instances/x",
	}
	for _, d := range bad {
		if err := guardWipe(root, d); err == nil {
			t.Errorf("guardWipe accepted %s", d)
		}
	}
	if err := guardWipe(root, filepath.Join(root, "instances", "ok")); err != nil {
		t.Errorf("guardWipe refused a real instance: %v", err)
	}
	for _, n := range []string{"", "..", "../x", "a/b", ".hidden", strings.Repeat("a", 65)} {
		if _, err := NewInstance(root, n); err == nil {
			t.Errorf("NewInstance accepted %q", n)
		}
	}

	// A forged Dir outside the root is refused, and the target survives.
	victim := t.TempDir()
	keep := filepath.Join(victim, "keep")
	if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (Instance{Name: "x", Root: root, Dir: victim}).Wipe(); err == nil {
		t.Error("Wipe accepted a directory outside the root")
	}
	// A symlink in the instance's place is refused, not followed.
	if runtime.GOOS != "windows" {
		inst, _ := NewInstance(root, "link")
		_ = os.MkdirAll(filepath.Dir(inst.Dir), 0o700)
		if err := os.Symlink(victim, inst.Dir); err != nil {
			t.Fatal(err)
		}
		if err := inst.Wipe(); err == nil {
			t.Error("Wipe followed a symlink")
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("victim file deleted: %v", err)
	}

	inst, _ := NewInstance(root, "real")
	if err := inst.Prepare(); err != nil {
		t.Fatal(err)
	}
	if err := inst.Wipe(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(inst.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("instance dir survived: %v", err)
	}
	if err := inst.Wipe(); err != nil {
		t.Errorf("wiping a missing instance: %v", err)
	}
}

func TestStateRoundTrip(t *testing.T) {
	inst, err := NewInstance(t.TempDir(), "rt")
	if err != nil {
		t.Fatal(err)
	}
	if err := inst.Prepare(); err != nil {
		t.Fatal(err)
	}
	want := State{Name: "rt", PID: 4242, Port: 3031, URL: "http://localhost:3031", Tag: "v1", Binary: "/x/osd",
		Layers: []string{"/a", "/b"}, Started: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	if err := inst.SaveState(want); err != nil {
		t.Fatal(err)
	}
	got, err := inst.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != want.Name || got.PID != want.PID || got.Port != want.Port || got.URL != want.URL ||
		got.Tag != want.Tag || got.Binary != want.Binary || !got.Started.Equal(want.Started) ||
		strings.Join(got.Layers, ",") != "/a,/b" {
		t.Errorf("round trip: got %+v, want %+v", got, want)
	}
	if err := inst.WritePID(4242); err != nil {
		t.Fatal(err)
	}
	if pid, err := inst.ReadPID(); err != nil || pid != 4242 {
		t.Errorf("pid %d %v", pid, err)
	}
	if err := inst.RemovePID(); err != nil {
		t.Fatal(err)
	}
	if _, err := inst.ReadPID(); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("pidfile survived: %v", err)
	}
	_ = os.WriteFile(inst.PidPath(), []byte("1\n"), 0o600)
	if _, err := inst.ReadPID(); err == nil {
		t.Error("pid 1 accepted")
	}
}

func TestEnvIsolates(t *testing.T) {
	inst, _ := NewInstance(t.TempDir(), "env")
	base := []string{"PATH=/usr/bin", "HOME=/home/someone", "GH_TOKEN=t", "GITHUB_TOKEN=t", "SAP_PASSWORD=p",
		"VSP_DEV_PASSWORD=p", "OSD_LAYERS=/x", "XDG_DATA_HOME=/home/someone/.local/share", "STG_PORT=1", "OSD_WARM=1"}
	env := inst.Env(base, 3099)
	m := map[string][]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = append(m[k], v)
	}
	for _, k := range []string{"GH_TOKEN", "GITHUB_TOKEN", "SAP_PASSWORD", "VSP_DEV_PASSWORD", "OSD_LAYERS"} {
		if _, ok := m[k]; ok {
			t.Errorf("%s passed through", k)
		}
	}
	want := map[string]string{"HOME": inst.HomeDir(), "XDG_DATA_HOME": inst.XDGDir(), "STG_DB_PATH": inst.DBPath(),
		"STG_PORT": "3099", "STG_TLS": "0", "STG_ADT_SID": "OSD", "PATH": "/usr/bin", "OSD_WARM": "1"}
	for k, v := range want {
		if len(m[k]) != 1 || m[k][0] != v {
			t.Errorf("%s = %v, want [%s]", k, m[k], v)
		}
	}
}

func TestReadyAndWaitReady(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/osd/ready":
			http.NotFound(w, r) // an older release: fall through to /osd/serving
		case "/osd/serving":
			if calls.Add(1) < 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"ready":false,"starting":true}`))
				return
			}
			_, _ = w.Write([]byte(`{"ready":true,"pid":1}`))
		}
	}))
	defer srv.Close()
	if err := WaitReady(context.Background(), srv.URL, 5*time.Second, 10*time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}
	if calls.Load() < 3 {
		t.Errorf("ready before it said so: %d calls", calls.Load())
	}

	ready := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/osd/ready" {
			_, _ = w.Write([]byte(`{"ready":true}`))
			return
		}
		t.Errorf("asked %s after /osd/ready answered", r.URL.Path)
	}))
	defer ready.Close()
	if ok, err := Ready(context.Background(), nil, ready.URL); !ok || err != nil {
		t.Errorf("Ready = %v, %v", ok, err)
	}

	never := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ready":false}`))
	}))
	defer never.Close()
	if err := WaitReady(context.Background(), never.URL, 100*time.Millisecond, 10*time.Millisecond, nil); err == nil {
		t.Error("WaitReady succeeded against a server that is never ready")
	}
	exited := make(chan struct{})
	close(exited)
	if err := WaitReady(context.Background(), never.URL, 5*time.Second, 10*time.Millisecond, exited); !errors.Is(err, ErrExited) {
		t.Errorf("want ErrExited, got %v", err)
	}
}
