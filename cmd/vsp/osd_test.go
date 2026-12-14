//go:build unix

package main

import (
	"bytes"
	"os/exec"
	"strings"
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
	if !strings.Contains(osdUpCmd.Long, "no logon check") || !strings.Contains(osdUpCmd.Long, "all\nnetwork interfaces") {
		t.Error("vsp osd up --help must say OSD has no logon check and listens on all interfaces")
	}
	if !strings.Contains(osdExposureWarning, "cannot be limited to 127.0.0.1") {
		t.Error("the up warning must not suggest a local-only bind")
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
