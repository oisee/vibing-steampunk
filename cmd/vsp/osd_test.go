//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oisee/vibing-steampunk/pkg/osd"
)

func TestOSDEnvLinesPinTheSystem(t *testing.T) {
	got := strings.Join(osdEnvLines(osd.State{URL: "http://localhost:3030"}), "\n")
	for _, want := range []string{"SAP_URL=http://localhost:3030", "SAP_USER=DEVELOPER", "SAP_CLIENT=001", "SAP_EXPECT=OSD.001/DEVELOPER"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in\n%s", want, got)
		}
	}
}

func TestOSDUpHelpWarnsAboutExposure(t *testing.T) {
	if !strings.Contains(osdUpCmd.Long, "no logon check") || !strings.Contains(osdUpCmd.Long, "--expose sets OSD_BIND=0.0.0.0") {
		t.Error("vsp osd up --help must say OSD has no logon check and what --expose does")
	}
	if !strings.Contains(osdExposureWarning, "ALL network interfaces") || !strings.Contains(osdExposureWarning, "no logon check") {
		t.Error("the --expose warning must name both risks")
	}
}

// Without --expose, a listener beyond loopback is refused; with it, allowed.
func TestOSDBindCheck(t *testing.T) {
	exposed := func(int) ([]string, error) { return []string{"0.0.0.0"}, nil }
	local := func(int) ([]string, error) { return nil, nil }
	unknown := func(int) ([]string, error) { return nil, osd.ErrListenUnknown }
	if _, err := checkOSDBind(3030, false, exposed); err == nil || !strings.Contains(err.Error(), "without --expose") {
		t.Errorf("exposed without --expose: %v", err)
	}
	if _, err := checkOSDBind(3030, true, exposed); err != nil {
		t.Errorf("exposed with --expose: %v", err)
	}
	if msg, err := checkOSDBind(3030, false, local); err != nil || !strings.Contains(msg, "loopback only") {
		t.Errorf("loopback: %q %v", msg, err)
	}
	if msg, err := checkOSDBind(3030, false, unknown); err != nil || !strings.Contains(msg, "not checked") {
		t.Errorf("unknown: %q %v", msg, err)
	}
}

// A failure after Start (here: writing the pidfile) stops the child vsp
// started, so no detached server is left without a down record.
func TestOSDUpStopsTheChildWhenTheRecordFails(t *testing.T) {
	root := t.TempDir()
	t.Setenv(osd.RootEnv, root)
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("no sleep")
	}
	fake := filepath.Join(t.TempDir(), "osd-fake")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()

	var pid int
	orig := osdWriteRecord
	osdWriteRecord = func(_ osd.Instance, st osd.State) error {
		pid = st.PID
		return errors.New("disk full")
	}
	t.Cleanup(func() { osdWriteRecord = orig })
	for k, v := range map[string]string{"name": "rec", "binary": fake, "port": strconv.Itoa(port)} {
		_ = osdUpCmd.Flags().Set(k, v)
	}
	t.Cleanup(func() {
		_ = osdUpCmd.Flags().Set("name", "default")
		_ = osdUpCmd.Flags().Set("binary", "")
		_ = osdUpCmd.Flags().Set("port", strconv.Itoa(osd.DefaultPort))
	})
	osdUpCmd.SetErr(io.Discard)
	osdUpCmd.SetContext(t.Context())
	t.Cleanup(func() { osdUpCmd.SetErr(nil); osdUpCmd.SetContext(context.Background()) })

	err = runOSDUp(osdUpCmd, nil)
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("up: %v", err)
	}
	if pid == 0 {
		t.Fatal("the child was never started")
	}
	if osd.Alive(pid) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Fatalf("child %d left running after a failed up", pid)
	}
}

func TestOSDUpRefusesABadName(t *testing.T) {
	t.Setenv(osd.RootEnv, t.TempDir())
	_ = osdUpCmd.Flags().Set("name", "../evil")
	t.Cleanup(func() { _ = osdUpCmd.Flags().Set("name", "default") })
	if err := runOSDUp(osdUpCmd, nil); err == nil || !strings.Contains(err.Error(), "invalid instance name") {
		t.Errorf("up with --name ../evil: %v", err)
	}
}

// down refuses a pidfile that names a live process other than the binary in
// state.json, and leaves both the process and the pidfile alone.
func TestOSDDownRefusesAForeignPid(t *testing.T) {
	root := t.TempDir()
	t.Setenv(osd.RootEnv, root)
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep")
	}
	p := exec.Command(sleep, "30")
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = p.Wait(); close(done) }()
	t.Cleanup(func() { _ = p.Process.Kill(); <-done })

	inst, _ := osd.NewInstance(root, "foreign")
	if err := inst.Prepare(); err != nil {
		t.Fatal(err)
	}
	_ = inst.WritePID(p.Process.Pid)
	_ = inst.SaveState(osd.State{Name: "foreign", PID: p.Process.Pid, Binary: root + "/vscode-v0/osd-linux-x64"})

	var out bytes.Buffer
	osdDownCmd.SetOut(&out)
	_ = osdDownCmd.Flags().Set("name", "foreign")
	t.Cleanup(func() { _ = osdDownCmd.Flags().Set("name", "default") })
	if err := runOSDDown(osdDownCmd, nil); err == nil {
		t.Fatal("down accepted a pid that is not osd")
	}
	select {
	case <-done:
		t.Fatal("down signalled a foreign process")
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := inst.ReadPID(); err != nil {
		t.Errorf("pidfile removed after a refusal: %v", err)
	}
}
