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

// Every platform asset of the pinned tag needs a pin line.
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
		if _, herr := hex.DecodeString(sum); !ok || len(sum) != 64 || herr != nil {
			t.Errorf("%s/%s: no 64-hex pin line for %s/%s (%q)", p[0], p[1], tag, asset, sum)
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
	_ = filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return nil
		}
		fi, err := e.Info()
		if err == nil && runtime.GOOS != "windows" && fi.Mode()&0o111 != 0 {
			t.Errorf("%s was made executable", p)
		}
		return nil
	})
}

func TestFetchVerifiedCacheIsNeverExecutable(t *testing.T) {
	body := []byte("#!/bin/sh\necho osd\n")
	srv := releaseServer(t, body, sum(body), nil)
	dir := t.TempDir()
	d := Downloader{Base: srv.URL, AllowHTTP: true, Pin: pinOf(sum(body))}
	path, want, err := d.Fetch(context.Background(), "v1", "osd-test", dir)
	if err != nil {
		t.Fatal(err)
	}
	if want != sum(body) {
		t.Errorf("want %s", want)
	}
	if b, _ := os.ReadFile(path); string(b) != string(body) {
		t.Error("cached copy differs")
	}
	assertNothingExecutable(t, dir)
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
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
			_, _, err := Downloader{Base: srv.URL, AllowHTTP: true, Pin: pinOf(c.pin)}.Fetch(context.Background(), "v1", "osd-test", dir)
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
	if _, _, err := (Downloader{Base: srv.URL, AllowHTTP: true, Pin: pinOf("")}).Fetch(context.Background(), "v1", "osd-test", t.TempDir()); err == nil || !strings.Contains(err.Error(), "no committed sha256") {
		t.Errorf("unpinned: %v", err)
	}
	if _, _, err := (Downloader{Base: srv.URL, Pin: pinOf(sum(body))}).Fetch(context.Background(), "v1", "osd-test", t.TempDir()); err == nil || !strings.Contains(err.Error(), "non-HTTPS") {
		t.Errorf("plain http: %v", err)
	}
}

func TestFetchReusesOnlyAVerifiedCopy(t *testing.T) {
	body := []byte("good")
	var hits atomic.Int32
	srv := releaseServer(t, body, sum(body), &hits)
	dir := t.TempDir()
	d := Downloader{Base: srv.URL, AllowHTTP: true, Pin: pinOf(sum(body))}
	if _, _, err := d.Fetch(context.Background(), "v1", "osd-test", dir); err != nil {
		t.Fatal(err)
	}
	n := hits.Load()
	if _, _, err := d.Fetch(context.Background(), "v1", "osd-test", dir); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != n {
		t.Error("a verified cached copy was downloaded again")
	}
	if err := os.WriteFile(filepath.Join(dir, "osd-test"), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, _, err := d.Fetch(context.Background(), "v1", "osd-test", dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "good" {
		t.Errorf("tampered copy kept: %q", b)
	}
}

// Stage hashes the bytes it writes into a new O_EXCL file, so a source
// swapped after Fetch verified it is refused, and every run gets its own
// 0700 directory.
func TestStageBindsTheHashToTheExecPath(t *testing.T) {
	src := filepath.Join(t.TempDir(), "osd-test")
	if err := os.WriteFile(src, []byte("good"), 0o600); err != nil {
		t.Fatal(err)
	}
	runs := filepath.Join(t.TempDir(), "runs")
	p1, s1, err := Stage(src, sum([]byte("good")), runs)
	if err != nil {
		t.Fatal(err)
	}
	p2, _, err := Stage(src, sum([]byte("good")), runs)
	if err != nil {
		t.Fatal(err)
	}
	if p1 == p2 || filepath.Dir(p1) == filepath.Dir(p2) {
		t.Errorf("two runs share an exec path: %s %s", p1, p2)
	}
	if s1 != sum([]byte("good")) {
		t.Errorf("sum %s", s1)
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{p1, filepath.Dir(p1)} {
			fi, _ := os.Stat(p)
			if fi.Mode().Perm()&0o077 != 0 || fi.Mode().Perm()&0o100 == 0 {
				t.Errorf("%s mode %v, want 0700", p, fi.Mode().Perm())
			}
		}
	}
	// The source changes after it was verified: the staged copy is refused.
	if err := os.WriteFile(src, []byte("swapped"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Stage(src, sum([]byte("good")), runs); !errors.Is(err, ErrChecksum) {
		t.Fatalf("want ErrChecksum, got %v", err)
	}
	entries, _ := os.ReadDir(runs)
	if len(entries) != 2 {
		t.Errorf("a refused stage left its directory: %d entries", len(entries))
	}
}

func TestNames(t *testing.T) {
	for _, n := range []string{"default", "a", "b-2", strings.Repeat("a", 32)} {
		if err := ValidName(n); err != nil {
			t.Errorf("refused %q: %v", n, err)
		}
	}
	for _, n := range []string{"", "..", "../x", "a/b", ".hidden", "A", "a_b", "a.b", strings.Repeat("a", 33)} {
		if _, err := NewInstance(t.TempDir(), n); err == nil {
			t.Errorf("NewInstance accepted %q", n)
		}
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

	victim := t.TempDir()
	keep := filepath.Join(victim, "keep")
	if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (Instance{Name: "x", Root: root, Dir: victim}).Wipe(); err == nil {
		t.Error("Wipe accepted a directory outside the root")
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
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("victim file deleted: %v", err)
	}
}

// A symlink anywhere below the root (the instance itself, or root/instances)
// is refused, so --fresh cannot delete outside the root. The root itself may
// be a symlink.
func TestWipeRefusesSymlinksBelowRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	plant := func(t *testing.T) (victim, keep string) {
		victim = t.TempDir()
		keep = filepath.Join(victim, "x", "keep")
		_ = os.MkdirAll(filepath.Dir(keep), 0o700)
		if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return victim, keep
	}
	t.Run("instance dir", func(t *testing.T) {
		root := t.TempDir()
		victim, keep := plant(t)
		_ = os.MkdirAll(filepath.Join(root, "instances"), 0o700)
		if err := os.Symlink(filepath.Join(victim, "x"), filepath.Join(root, "instances", "x")); err != nil {
			t.Fatal(err)
		}
		inst, _ := NewInstance(root, "x")
		if err := inst.Wipe(); err == nil {
			t.Error("Wipe followed a symlinked instance")
		}
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("victim deleted: %v", err)
		}
	})
	t.Run("instances parent", func(t *testing.T) {
		root := t.TempDir()
		victim, keep := plant(t)
		if err := os.Symlink(victim, filepath.Join(root, "instances")); err != nil {
			t.Fatal(err)
		}
		inst, _ := NewInstance(root, "x")
		if err := inst.Wipe(); err == nil {
			t.Error("Wipe followed a symlinked instances directory")
		}
		if err := inst.Prepare(); err == nil {
			t.Error("Prepare followed a symlinked instances directory")
		}
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("victim deleted: %v", err)
		}
	})
	t.Run("symlinked root is fine", func(t *testing.T) {
		real := t.TempDir()
		link := filepath.Join(t.TempDir(), "root")
		if err := os.Symlink(real, link); err != nil {
			t.Fatal(err)
		}
		inst, _ := NewInstance(link, "x")
		if err := inst.Prepare(); err != nil {
			t.Fatal(err)
		}
		if err := inst.Wipe(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(real, "instances", "x")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("not wiped: %v", err)
		}
	})
}

func TestStateRoundTrip(t *testing.T) {
	inst, err := NewInstance(t.TempDir(), "rt")
	if err != nil {
		t.Fatal(err)
	}
	if err := inst.Prepare(); err != nil {
		t.Fatal(err)
	}
	want := State{Name: "rt", PID: 4242, Port: 3031, URL: "http://localhost:3031", Tag: "v1", Binary: "/x/run-1/osd",
		Source: "/x/osd", SHA256: "ab", Expose: true, Layers: []string{"/a", "/b"}, Started: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	if err := inst.SaveState(want); err != nil {
		t.Fatal(err)
	}
	got, err := inst.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != want.Name || got.PID != want.PID || got.Port != want.Port || got.URL != want.URL ||
		got.Tag != want.Tag || got.Binary != want.Binary || got.Source != want.Source || got.SHA256 != want.SHA256 ||
		got.Expose != want.Expose || !got.Started.Equal(want.Started) || strings.Join(got.Layers, ",") != "/a,/b" {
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

func TestEnvIsAnAllowlist(t *testing.T) {
	inst, _ := NewInstance(t.TempDir(), "env")
	base := []string{"PATH=/usr/bin", "LANG=C.UTF-8", "LC_ALL=C", "TZ=UTC", "TMPDIR=/tmp/elsewhere",
		"HOME=/home/someone", "XDG_DATA_HOME=/home/someone/.local/share",
		"GH_TOKEN=t", "GITHUB_TOKEN=t", "SAP_PASSWORD=p", "SAP_COOKIE_STRING=c", "SAP_SAML_PASSWORD=p",
		"SAP_USER=u", "VSP_DEV_PASSWORD=p", "AWS_ACCESS_KEY_ID=a", "AWS_SECRET_ACCESS_KEY=s",
		"AZURE_CLIENT_SECRET=s", "SSH_AUTH_SOCK=/s", "OSD_BIND=0.0.0.0", "OSD_LAYERS=/x", "OSD_SID=XYZ",
		"STG_ADT_SID=XYZ", "STG_PORT=1"}
	check := func(env []string, expose bool) {
		m := map[string][]string{}
		for _, kv := range env {
			k, v, _ := strings.Cut(kv, "=")
			m[k] = append(m[k], v)
		}
		want := map[string]string{"PATH": "/usr/bin", "LANG": "C.UTF-8", "LC_ALL": "C", "TZ": "UTC",
			"HOME": inst.HomeDir(), "XDG_DATA_HOME": inst.XDGDir(), "TMPDIR": inst.TmpDir(),
			"STG_DB_PATH": inst.DBPath(), "STG_PORT": "3099", "STG_TLS": "0"}
		if expose {
			want["OSD_BIND"] = "0.0.0.0"
		}
		if runtime.GOOS == "windows" {
			for _, k := range []string{"USERPROFILE", "LOCALAPPDATA", "TEMP", "TMP"} {
				delete(m, k)
			}
		}
		for k, v := range want {
			if len(m[k]) != 1 || m[k][0] != v {
				t.Errorf("expose=%v: %s = %v, want [%s]", expose, k, m[k], v)
			}
		}
		for k := range m {
			if _, ok := want[k]; !ok {
				t.Errorf("expose=%v: %s passed through", expose, k)
			}
		}
	}
	check(inst.Env(base, 3099, false), false)
	check(inst.Env(base, 3099, true), true)
}

func TestReadyAndWaitReady(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/osd/ready" {
			t.Errorf("asked %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"ready":false,"starting":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"ready":true}`))
	}))
	defer srv.Close()
	if err := WaitReady(context.Background(), srv.URL, 5*time.Second, 10*time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}
	if calls.Load() < 3 {
		t.Errorf("ready before it said so: %d calls", calls.Load())
	}

	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	if ok, err := Ready(context.Background(), nil, old.URL); ok || err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("a release without /osd/ready: %v, %v", ok, err)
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

func TestCheckSID(t *testing.T) {
	serve := func(sid string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != SystemInformationPath {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(`{"systemID":"` + sid + `","client":"001","userName":"DEVELOPER"}`))
		}))
		t.Cleanup(s.Close)
		return s
	}
	if err := CheckSID(context.Background(), nil, serve("OSD").URL); err != nil {
		t.Errorf("OSD refused: %v", err)
	}
	if err := CheckSID(context.Background(), nil, serve("OS2").URL); err == nil || !strings.Contains(err.Error(), `"OS2"`) {
		t.Errorf("OS2 accepted or unclear: %v", err)
	}
}

func TestParseProcNet(t *testing.T) {
	tcp := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:0BD2 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 1 1 0 100 0 0 10 0
   1: 00000000:0BD2 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 2 1 0 100 0 0 10 0
   2: 0100007F:0BD2 0100007F:D431 01 00000000:00000000 00:00000000 00000000  1000        0 3 1 0 100 0 0 10 0
   3: 00000000:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 4 1 0 100 0 0 10 0
`
	ips := parseProcNet(tcp, 3026)
	if len(ips) != 2 || ips[0].String() != "127.0.0.1" || ips[1].String() != "0.0.0.0" {
		t.Fatalf("tcp: %v", ips)
	}
	if got := nonLoopback(ips); len(got) != 1 || got[0] != "0.0.0.0" {
		t.Errorf("nonLoopback %v", got)
	}
	tcp6 := `  sl  local_address                         remote_address                        st
   0: 00000000000000000000000001000000:0BD2 00000000000000000000000000000000:0000 0A 0
   1: 00000000000000000000000000000000:0BD2 00000000000000000000000000000000:0000 0A 0
`
	ips = parseProcNet(tcp6, 3026)
	if len(ips) != 2 || ips[0].String() != "::1" || ips[1].String() != "::" {
		t.Fatalf("tcp6: %v", ips)
	}
	if got := nonLoopback(ips); len(got) != 1 || got[0] != "::" {
		t.Errorf("nonLoopback6 %v", got)
	}
}
