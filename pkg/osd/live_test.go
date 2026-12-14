//go:build osdlive

package osd

// The live path: download the pinned release, start it, wait until ready,
// stop it. Not SAP and needs no secret, but it downloads about 110 MB and
// takes 30-60 s, so it runs only with the osdlive tag:
//
//	go test -tags osdlive -run TestLive -v -timeout 15m ./pkg/osd/
//
// Set VSP_OSD_ROOT to reuse a download between runs, OSD_LIVE_PORT to move
// off 3939.

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
)

func TestLiveUpDown(t *testing.T) {
	root := os.Getenv(RootEnv)
	if root == "" {
		root = t.TempDir()
	}
	port := 3939
	if p := os.Getenv("OSD_LIVE_PORT"); p != "" {
		fmt.Sscan(p, &port)
	}
	asset, err := AssetName(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip(err)
	}
	t0 := time.Now()
	bin, err := Downloader{}.Fetch(context.Background(), PinnedTag(), asset, BinaryDir(root, PinnedTag()))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("fetch+verify: %s", time.Since(t0))
	inst, err := NewInstance(root, "live-test")
	if err != nil {
		t.Fatal(err)
	}
	if err := inst.Wipe(); err != nil {
		t.Fatal(err)
	}
	if err := inst.Prepare(); err != nil {
		t.Fatal(err)
	}
	t1 := time.Now()
	proc, exited, err := Start(bin, nil, inst, inst.Env(os.Environ(), port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop(proc.Pid, bin, 15*time.Second) })
	url := fmt.Sprintf("http://localhost:%d", port)
	if err := WaitReady(context.Background(), url, 5*time.Minute, 2*time.Second, exited); err != nil {
		b, _ := os.ReadFile(inst.LogPath())
		t.Fatalf("%v\n%s", err, b)
	}
	t.Logf("ready after %s", time.Since(t1))
	if err := VerifyOSD(proc.Pid, bin); err != nil {
		t.Fatal(err)
	}
	if err := Stop(proc.Pid, bin, 15*time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(20 * time.Second):
		t.Fatal("osd did not exit")
	}
}
