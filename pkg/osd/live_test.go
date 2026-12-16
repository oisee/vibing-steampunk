//go:build osdlive

package osd

// The live path: download the pinned release, stage it, start it, wait until
// ready, check the bind and the SID, stop it. Not SAP and needs no secret,
// but it downloads about 110 MB and takes 30-60 s, so it runs only with the
// osdlive tag:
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
	src, want, err := Downloader{}.Fetch(context.Background(), PinnedTag(), asset, BinaryDir(root, PinnedTag()))
	if err != nil {
		t.Fatal(err)
	}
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
	bin, _, err := Stage(src, want, inst.RunsDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("fetch+verify+stage: %s", time.Since(t0))

	run := func(label string) {
		t1 := time.Now()
		proc, exited, err := Start(bin, nil, inst, inst.Env(os.Environ(), port, false))
		if err != nil {
			t.Fatal(err)
		}
		start, err := ProcStartTime(proc.Pid)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = Stop(proc.Pid, bin, start, 15*time.Second) })
		url := fmt.Sprintf("http://localhost:%d", port)
		if err := WaitReady(context.Background(), url, 5*time.Minute, time.Second, exited); err != nil {
			b, _ := os.ReadFile(inst.LogPath())
			t.Fatalf("%v\n%s", err, b)
		}
		t.Logf("%s: ready after %s", label, time.Since(t1))
		if exposed, err := ExposedListeners(port); err != nil || len(exposed) != 0 {
			t.Errorf("listens beyond loopback: %v %v", exposed, err)
		}
		if err := CheckSID(context.Background(), nil, url); err != nil {
			t.Error(err)
		}
		if err := VerifyOSD(proc.Pid, bin); err != nil {
			t.Fatal(err)
		}
		t2 := time.Now()
		if err := Stop(proc.Pid, bin, start, 15*time.Second); err != nil {
			t.Fatal(err)
		}
		select {
		case <-exited:
		case <-time.After(20 * time.Second):
			t.Fatal("osd did not exit")
		}
		t.Logf("%s: down in %s", label, time.Since(t2))
	}
	run("cold")
	run("restart")
}
