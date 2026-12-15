package main

// `vsp osd` runs open-steamgate (OSD) as a local sidecar: a pinned, verified
// release binary on throwaway state, for trying vsp without a SAP system. It
// ports .github/ci/osd-up.sh to Go; the logic lives in pkg/osd.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/oisee/vibing-steampunk/pkg/osd"
	"github.com/spf13/cobra"
)

const osdExposureWarning = `WARNING: --expose: OSD listens on ALL network interfaces (OSD_BIND=0.0.0.0)
         and has no logon check (any user, any password). Anyone who can
         reach port %d on this machine can read and change its ABAP system.
`

var osdCmd = &cobra.Command{
	Use:   "osd",
	Short: "Run open-steamgate (OSD), a local ABAP server, as a sidecar to try vsp against",
	Long: `Run open-steamgate (OSD, github.com/oisee/open-steamgate, MIT) locally.

OSD is a local ABAP application server that speaks ADT, shipped as a single
binary. vsp downloads the release pinned in this build, verifies it against
the sha256 committed in vsp and the release's own .sha256, and runs a fresh,
re-hashed copy of it on state of its own, so it never touches
~/.local/share/open-steamgate. No SAP system is contacted.

  vsp osd up                    # download, verify, start, wait until ready
  vsp osd up --layer ./mysrc    # with an abapGit folder or zip layered on top
  vsp osd status                # is it running and ready
  eval "$(vsp osd env)"         # point vsp at it
  vsp osd down                  # stop the process vsp started

The system is SID OSD, client 001, user DEVELOPER. OSD has no logon check;
it listens on loopback (127.0.0.1, ::1) unless 'up --expose' is given.

Downloads are cached in <user cache dir>/vsp/osd/downloads/<tag>/, instance
state in <user cache dir>/vsp/osd/instances/<name>/ (override the root with
VSP_OSD_ROOT).`,
}

var osdUpCmd = &cobra.Command{
	Use:   "up",
	Short: "Download (pinned, verified) and start an OSD instance, then wait until it is ready",
	Long: `Start an OSD instance and wait until it answers ready.

Without --binary, the release asset for this platform at the pinned tag is
downloaded over HTTPS from GitHub and must match both its release .sha256 and
the sha256 committed in vsp; anything else is deleted. The cached download
is never run: each up copies it into a new 0700 directory, hashing the copy
against the pin, and runs that copy.

Each instance (--name) has its own XDG_DATA_HOME, HOME, TMPDIR and database
under its state directory; --fresh wipes that directory first. The binary
gets only PATH, LANG, LC_*, TZ and what vsp sets; tokens, SAP_* and VSP_*
settings and cloud credentials stay out. STG_TLS=0 turns off its second
(HTTPS) listener.

Network: OSD has no logon check. It binds to loopback by default, and vsp
checks after start that nothing listens on the port on another address
(Linux), stopping it otherwise. --expose sets OSD_BIND=0.0.0.0 and makes it
reachable from the network: only on a network you trust.

vsp never edits your .vsp.json; up prints the lines to add.`,
	Args: cobra.NoArgs,
	RunE: runOSDUp,
}

var osdStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show whether the OSD instance is running and ready",
	Args:  cobra.NoArgs,
	RunE:  runOSDStatus,
}

var osdDownCmd = &cobra.Command{
	Use:   "down",
	Short: "Stop the OSD instance vsp started (only that PID, after checking it is the osd binary)",
	Long: `Stop the OSD instance vsp started, and nothing else.

Linux: a pidfd is opened, /proc/<pid>/exe is checked through it, and the
signals go through the fd, so a reused PID can never be hit.
Windows: one process handle is opened, its image checked, and the process
terminated through that handle.
macOS and the BSDs have neither: the executable and the start time recorded
at up are checked immediately before each signal. That narrows the PID-reuse
race but does not close it.`,
	Args: cobra.NoArgs,
	RunE:  runOSDDown,
}

var osdEnvCmd = &cobra.Command{
	Use:   "env",
	Short: "Print export lines that point vsp at the running OSD instance",
	Long: `Print export lines for the running OSD instance:

  eval "$(vsp osd env)"
  vsp search 'ZCL_*'

SAP_PASSWORD is a placeholder: OSD accepts any password, and vsp needs one.`,
	Args: cobra.NoArgs,
	RunE: runOSDEnv,
}

func init() {
	for _, c := range []*cobra.Command{osdUpCmd, osdStatusCmd, osdDownCmd, osdEnvCmd} {
		c.Flags().String("name", "default", "Instance name: lower-case letters, digits and '-', at most 32")
		c.SilenceUsage = true
		osdCmd.AddCommand(c)
	}
	osdUpCmd.Flags().Int("port", osd.DefaultPort, "HTTP port (STG_PORT)")
	osdUpCmd.Flags().StringArray("layer", nil, "Folder or zip layered on top of the system (osd up --layer); repeatable")
	osdUpCmd.Flags().String("binary", "", "Run a copy of this osd binary instead of the pinned release")
	osdUpCmd.Flags().Bool("fresh", false, "Wipe the instance's state directory first")
	osdUpCmd.Flags().Bool("expose", false, "Listen on all interfaces (OSD_BIND=0.0.0.0); OSD has no logon check")
	osdUpCmd.Flags().Duration("timeout", 300*time.Second, "How long to wait for /osd/ready")
	rootCmd.AddCommand(osdCmd)
}

func osdInstance(cmd *cobra.Command) (osd.Instance, error) {
	name, _ := cmd.Flags().GetString("name")
	root, err := osd.Root()
	if err != nil {
		return osd.Instance{}, err
	}
	return osd.NewInstance(root, name)
}

// osdRunning reports the instance's verified live PID, or 0.
func osdRunning(inst osd.Instance) (int, osd.State, error) {
	st, stErr := inst.LoadState()
	pid, err := inst.ReadPID()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, st, nil
		}
		return 0, st, err
	}
	if !osd.Alive(pid) {
		return 0, st, nil
	}
	if stErr != nil {
		return 0, st, fmt.Errorf("osd: pid %d is alive but %s is unreadable: %w", pid, inst.StatePath(), stErr)
	}
	if err := osd.VerifyOSD(pid, st.Binary); err != nil {
		return 0, st, err
	}
	return pid, st, nil
}

// checkOSDBind refuses an instance that listens beyond loopback without
// --expose. listeners is osd.ExposedListeners outside tests.
func checkOSDBind(port int, expose bool, listeners func(int) ([]string, error)) (string, error) {
	addrs, err := listeners(port)
	if errors.Is(err, osd.ErrListenUnknown) {
		return "bind not checked on this platform", nil
	}
	if err != nil {
		return "", fmt.Errorf("osd: check the bind of port %d: %w", port, err)
	}
	if len(addrs) > 0 && !expose {
		return "", fmt.Errorf("osd: port %d listens on %s, beyond loopback, without --expose; stopped", port, strings.Join(addrs, ", "))
	}
	if len(addrs) > 0 {
		return "listening on " + strings.Join(addrs, ", ") + " (--expose)", nil
	}
	return "listening on loopback only", nil
}

func runOSDUp(cmd *cobra.Command, _ []string) error {
	inst, err := osdInstance(cmd)
	if err != nil {
		return err
	}
	port, _ := cmd.Flags().GetInt("port")
	layers, _ := cmd.Flags().GetStringArray("layer")
	binFlag, _ := cmd.Flags().GetString("binary")
	fresh, _ := cmd.Flags().GetBool("fresh")
	expose, _ := cmd.Flags().GetBool("expose")
	timeout, _ := cmd.Flags().GetDuration("timeout")
	if port < 1 || port > 65535 {
		return fmt.Errorf("osd: bad --port %d", port)
	}
	stderr := cmd.ErrOrStderr()

	if pid, st, err := osdRunning(inst); err != nil {
		return err
	} else if pid != 0 {
		return fmt.Errorf("osd: instance %q is already running (pid %d, %s); run 'vsp osd down --name %s' first", inst.Name, pid, st.URL, inst.Name)
	}
	if fresh {
		if err := inst.Wipe(); err != nil {
			return err
		}
		fmt.Fprintf(stderr, "osd: wiped %s\n", inst.Dir)
	}
	if err := portFree(port); err != nil {
		return err
	}

	var absLayers []string
	for _, l := range layers {
		a, err := filepath.Abs(l)
		if err != nil {
			return err
		}
		if _, err := os.Stat(a); err != nil {
			return fmt.Errorf("osd: layer %s: %w", l, err)
		}
		absLayers = append(absLayers, a)
	}

	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer stop()

	t0 := time.Now()
	var source, want, tag string
	if binFlag != "" {
		source, err = filepath.Abs(binFlag)
		if err != nil {
			return err
		}
		if fi, err := os.Stat(source); err != nil || !fi.Mode().IsRegular() {
			return fmt.Errorf("osd: --binary %s is not a file", binFlag)
		}
		tag = "(--binary)"
	} else {
		tag = osd.PinnedTag()
		asset, err := osd.AssetName(runtime.GOOS, runtime.GOARCH)
		if err != nil {
			return err
		}
		fmt.Fprintf(stderr, "osd: fetching %s %s (verified against the pinned sha256)\n", tag, asset)
		source, want, err = osd.Downloader{}.Fetch(ctx, tag, asset, osd.BinaryDir(inst.Root, tag))
		if err != nil {
			return err
		}
	}

	if err := inst.Prepare(); err != nil {
		return err
	}
	if err := inst.CleanRuns(); err != nil {
		return err
	}
	binary, sum, err := osd.Stage(source, want, inst.RunsDir())
	if err != nil {
		return err
	}
	fmt.Fprintf(stderr, "osd: %s sha256 %s staged after %s\n", binary, sum, time.Since(t0).Round(100*time.Millisecond))
	if expose {
		fmt.Fprintf(stderr, osdExposureWarning, port)
	}
	proc, exited, err := osd.Start(binary, absLayers, inst, inst.Env(os.Environ(), port, expose))
	if err != nil {
		return fmt.Errorf("osd: start %s: %w", binary, err)
	}
	st := osd.State{
		Name: inst.Name, PID: proc.Pid, Port: port, URL: fmt.Sprintf("http://localhost:%d", port),
		Tag: tag, Binary: binary, Source: source, SHA256: sum, Expose: expose,
		Layers: absLayers, Started: time.Now().UTC().Truncate(time.Second),
	}
	// From here on every failure stops the child through the handle vsp
	// holds, so no detached server is left without a down record.
	abort := func(err error) error {
		if serr := osd.StopChild(proc, exited, 15*time.Second); serr != nil {
			err = fmt.Errorf("%w (and stopping pid %d failed: %v)", err, proc.Pid, serr)
		}
		_ = inst.RemovePID()
		tailLog(stderr, inst.LogPath(), 40)
		return err
	}
	// Read while vsp still holds the unreaped child, so the PID is its own.
	if st.ProcStart, err = osd.ProcStartTime(proc.Pid); err != nil {
		return abort(fmt.Errorf("osd: start time of pid %d: %w", proc.Pid, err))
	}
	if err := osdWriteRecord(inst, st); err != nil {
		return abort(fmt.Errorf("osd: record pid %d: %w", proc.Pid, err))
	}
	fmt.Fprintf(stderr, "osd: started pid %d, waiting up to %s for %s%s (log: %s)\n", proc.Pid, timeout, st.URL, osd.ReadyPath, inst.LogPath())

	t1 := time.Now()
	if err := osd.WaitReady(ctx, st.URL, timeout, time.Second, exited); err != nil {
		return abort(err)
	}
	ready := time.Since(t1)
	bind, err := checkOSDBind(port, expose, osd.ExposedListeners)
	if err != nil {
		return abort(err)
	}
	sidCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := osd.CheckSID(sidCtx, nil, st.URL); err != nil {
		return abort(err)
	}
	fmt.Fprintf(stderr, "osd: ready after %s (start) / %s (total); %s\n", ready.Round(100*time.Millisecond), time.Since(t0).Round(100*time.Millisecond), bind)
	printOSDConnect(cmd.OutOrStdout(), st)
	return nil
}

// osdWriteRecord writes the pidfile and state.json; a variable so a test can
// make it fail after Start.
var osdWriteRecord = func(inst osd.Instance, st osd.State) error {
	if err := inst.WritePID(st.PID); err != nil {
		return err
	}
	return inst.SaveState(st)
}

func portFree(port int) error {
	l, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return fmt.Errorf("osd: port %d is in use (pass --port): %w", port, err)
	}
	return l.Close()
}

func tailLog(w io.Writer, path string, n int) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	fmt.Fprintf(w, "--- last lines of %s ---\n%s\n", path, strings.Join(lines, "\n"))
}

func osdEnvLines(st osd.State) []string {
	return []string{
		"SAP_URL=" + st.URL,
		"SAP_USER=" + osd.User,
		"SAP_PASSWORD=osd",
		"SAP_CLIENT=" + osd.Client,
		fmt.Sprintf("SAP_EXPECT=%s.%s/%s", osd.SID, osd.Client, osd.User),
	}
}

func printOSDConnect(w io.Writer, st osd.State) {
	fmt.Fprintf(w, "OSD %s is ready on %s (SID %s, client %s, user %s)\n\n", st.Tag, st.URL, osd.SID, osd.Client, osd.User)
	fmt.Fprintln(w, "Point vsp at it (OSD accepts any password; vsp needs one):")
	fmt.Fprintf(w, "  %s vsp search 'ZCL_*'\n", strings.Join(osdEnvLines(st), " "))
	fmt.Fprintln(w, "  # or: eval \"$(vsp osd env)\"")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Or add a system to .vsp.json yourself (vsp does not edit it), then set VSP_OSD_PASSWORD=osd:")
	fmt.Fprintf(w, `  "osd": {
    "url": %q,
    "user": %q,
    "client": %q,
    "expect": "%s.%s/%s"
  }
`, st.URL, osd.User, osd.Client, osd.SID, osd.Client, osd.User)
}

func runOSDStatus(cmd *cobra.Command, _ []string) error {
	inst, err := osdInstance(cmd)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	pid, st, err := osdRunning(inst)
	if err != nil {
		return err
	}
	if pid == 0 {
		fmt.Fprintf(out, "osd %s: not running (state dir %s)\n", inst.Name, inst.Dir)
		return fmt.Errorf("osd: instance %q is not running", inst.Name)
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
	defer cancel()
	ready, rerr := osd.Ready(ctx, nil, st.URL)
	verdict := "ready"
	if !ready {
		verdict = "running, not ready"
		if rerr != nil {
			verdict += " (" + rerr.Error() + ")"
		}
	}
	bind, berr := checkOSDBind(st.Port, st.Expose, osd.ExposedListeners)
	if berr != nil {
		bind = berr.Error()
	}
	fmt.Fprintf(out, "osd %s: %s\n", inst.Name, verdict)
	fmt.Fprintf(out, "  url      %s\n  pid      %d\n  tag      %s\n  binary   %s\n  sha256   %s\n", st.URL, pid, st.Tag, st.Binary, st.SHA256)
	fmt.Fprintf(out, "  started  %s (%s ago)\n  state    %s\n  log      %s\n",
		st.Started.Format(time.RFC3339), time.Since(st.Started).Round(time.Second), inst.Dir, inst.LogPath())
	for _, l := range st.Layers {
		fmt.Fprintf(out, "  layer    %s\n", l)
	}
	fmt.Fprintf(out, "  bind     %s\n  note     no logon check\n", bind)
	if !ready {
		return fmt.Errorf("osd: instance %q is not ready", inst.Name)
	}
	return berr
}

func runOSDDown(cmd *cobra.Command, _ []string) error {
	inst, err := osdInstance(cmd)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	pid, err := inst.ReadPID()
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(out, "osd %s: not running (no pidfile)\n", inst.Name)
		return nil
	}
	if err != nil {
		return err
	}
	if !osd.Alive(pid) {
		fmt.Fprintf(out, "osd %s: pid %d is gone; removing the stale pidfile\n", inst.Name, pid)
		return inst.RemovePID()
	}
	st, err := inst.LoadState()
	if err != nil {
		return fmt.Errorf("osd: cannot tell what pid %d is without %s: %w", pid, inst.StatePath(), err)
	}
	if err := osd.Stop(pid, st.Binary, st.ProcStart, 15*time.Second); err != nil {
		return err
	}
	if err := inst.RemovePID(); err != nil {
		return err
	}
	fmt.Fprintf(out, "osd %s: stopped pid %d\n", inst.Name, pid)
	return nil
}

func runOSDEnv(cmd *cobra.Command, _ []string) error {
	inst, err := osdInstance(cmd)
	if err != nil {
		return err
	}
	pid, st, err := osdRunning(inst)
	if err != nil {
		return err
	}
	if pid == 0 {
		return fmt.Errorf("osd: instance %q is not running; run 'vsp osd up' first", inst.Name)
	}
	for _, l := range osdEnvLines(st) {
		fmt.Fprintf(cmd.OutOrStdout(), "export %s\n", l)
	}
	return nil
}
