package osd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// RootEnv overrides the OSD root (default: os.UserCacheDir()/vsp/osd).
const RootEnv = "VSP_OSD_ROOT"

// DefaultPort is OSD's own default (STG_PORT).
const DefaultPort = 3030

// Fixed identity of an OSD system. OSD has no logon check: any user and any
// password are accepted.
const (
	SID    = "OSD"
	Client = "001"
	User   = "DEVELOPER"
)

// Root is the directory that holds downloaded binaries and instances.
func Root() (string, error) {
	if r := os.Getenv(RootEnv); r != "" {
		return filepath.Abs(r)
	}
	c, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(c, "vsp", "osd"), nil
}

// BinaryDir is where the downloads of tag are cached (sources, never run).
func BinaryDir(root, tag string) string { return filepath.Join(root, "downloads", tag) }

var nameRe = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// ValidName reports whether name is a safe instance directory name.
func ValidName(name string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("osd: invalid instance name %q (lower-case letters, digits and '-', 1 to 32)", name)
	}
	return nil
}

// Instance is one OSD sidecar's state directory.
type Instance struct {
	Name string
	Root string // the OSD root
	Dir  string // Root/instances/Name
}

// NewInstance resolves an instance under root.
func NewInstance(root, name string) (Instance, error) {
	if err := ValidName(name); err != nil {
		return Instance{}, err
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return Instance{}, err
	}
	return Instance{Name: name, Root: root, Dir: filepath.Join(root, "instances", name)}, nil
}

func (i Instance) XDGDir() string    { return filepath.Join(i.Dir, "xdg") }
func (i Instance) HomeDir() string   { return filepath.Join(i.Dir, "home") }
func (i Instance) DBPath() string    { return filepath.Join(i.Dir, "db", "osd.sqlite") }
func (i Instance) CwdDir() string    { return filepath.Join(i.Dir, "cwd") }
func (i Instance) TmpDir() string    { return filepath.Join(i.Dir, "tmp") }
func (i Instance) RunsDir() string   { return filepath.Join(i.Dir, "runs") }
func (i Instance) LogPath() string   { return filepath.Join(i.Dir, "osd.log") }
func (i Instance) PidPath() string   { return filepath.Join(i.Dir, "osd.pid") }
func (i Instance) StatePath() string { return filepath.Join(i.Dir, "state.json") }

// Prepare creates the instance's directories, after checking that no
// component below the root is a symlink.
func (i Instance) Prepare() error {
	if err := os.MkdirAll(i.Root, 0o700); err != nil {
		return err
	}
	if _, err := resolveBelowRoot(i.Root, i.Dir); err != nil {
		return err
	}
	for _, d := range []string{i.XDGDir(), i.HomeDir(), filepath.Dir(i.DBPath()), i.CwdDir(), i.TmpDir(), i.RunsDir()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// Wipe removes the instance directory (--fresh). It refuses anything that is
// not exactly Root/instances/<valid name>, any symlink on the path below the
// root, and a resolved path that leaves the resolved root.
func (i Instance) Wipe() error {
	if err := guardWipe(i.Root, i.Dir); err != nil {
		return err
	}
	return removeBelowRoot(i.Root, i.Dir)
}

// CleanRuns removes the per-run exec directories of earlier runs.
func (i Instance) CleanRuns() error {
	return removeBelowRoot(i.Root, i.RunsDir())
}

func guardWipe(root, dir string) error {
	if root == "" || !filepath.IsAbs(root) || !filepath.IsAbs(dir) {
		return fmt.Errorf("osd: refusing to wipe %q: paths must be absolute", dir)
	}
	parent := filepath.Join(filepath.Clean(root), "instances")
	rel, err := filepath.Rel(parent, filepath.Clean(dir))
	if err != nil || strings.ContainsAny(rel, `/\`) || ValidName(rel) != nil {
		return fmt.Errorf("osd: refusing to wipe %s: not an instance directory under %s", dir, parent)
	}
	return nil
}

// resolveBelowRoot checks every existing component of target below root with
// Lstat (a symlink anywhere is refused) and returns target resolved, which
// must lie inside the resolved root. The root itself may be a symlink.
func resolveBelowRoot(root, target string) (string, error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("osd: resolve root %s: %w", root, err)
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("osd: refusing %s: not below %s", target, root)
	}
	cur := filepath.Clean(root)
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return "", err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("osd: refusing %s: %s is a symlink", target, cur)
		}
	}
	real := filepath.Join(realRoot, rel)
	if r, err := filepath.EvalSymlinks(target); err == nil {
		real = r
	}
	in, err := filepath.Rel(realRoot, real)
	if err != nil || in == "." || in == ".." || strings.HasPrefix(in, ".."+string(filepath.Separator)) || filepath.IsAbs(in) {
		return "", fmt.Errorf("osd: refusing %s: resolves to %s, outside %s", target, real, realRoot)
	}
	return real, nil
}

func removeBelowRoot(root, target string) error {
	real, err := resolveBelowRoot(root, target)
	if err != nil {
		return err
	}
	fi, err := os.Lstat(real)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("osd: refusing to remove %s: not a directory", real)
	}
	return os.RemoveAll(real)
}

// State is what `vsp osd up` records for status, env and down.
type State struct {
	Name   string `json:"name"`
	PID    int    `json:"pid"`
	Port   int    `json:"port"`
	URL    string `json:"url"`
	Tag    string `json:"tag"`
	Binary string `json:"binary"` // the exec path; down requires /proc/<pid>/exe to be it
	Source string `json:"source"` // the cached download or --binary it was copied from
	SHA256 string `json:"sha256"`
	Expose bool   `json:"expose,omitempty"`
	// ProcStart is the start time of PID as the OS reports it; macOS and the
	// BSDs check it before each signal, since they have no pidfd.
	ProcStart string    `json:"proc_start,omitempty"`
	Layers    []string  `json:"layers,omitempty"`
	Started   time.Time `json:"started"`
}

// SaveState writes state.json atomically.
func (i Instance) SaveState(s State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(i.StatePath(), append(b, '\n'))
}

// LoadState reads state.json.
func (i Instance) LoadState() (State, error) {
	var s State
	b, err := os.ReadFile(i.StatePath())
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("osd: %s: %w", i.StatePath(), err)
	}
	return s, nil
}

// WritePID writes the pidfile.
func (i Instance) WritePID(pid int) error {
	return writeAtomic(i.PidPath(), []byte(strconv.Itoa(pid)+"\n"))
}

// ReadPID reads the pidfile.
func (i Instance) ReadPID() (int, error) {
	b, err := os.ReadFile(i.PidPath())
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return 0, fmt.Errorf("osd: bad pidfile %s", i.PidPath())
	}
	return pid, nil
}

// RemovePID deletes the pidfile.
func (i Instance) RemovePID() error {
	err := os.Remove(i.PidPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func writeAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// passEnv is what the child inherits from vsp's environment; everything else
// (tokens, SAP_* and VSP_* settings, cloud credentials, OSD_* and STG_*
// overrides) is left out.
func passEnv(k string) bool {
	u := strings.ToUpper(k)
	switch u {
	case "PATH", "LANG", "TZ":
		return true
	}
	if strings.HasPrefix(u, "LC_") {
		return true
	}
	if runtime.GOOS == "windows" {
		switch u {
		case "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT":
			return true
		}
	}
	return false
}

// Env builds the child's environment from an allowlist: PATH, LANG, LC_*,
// TZ (and on Windows the few variables a process needs to start), plus what
// vsp sets: HOME, XDG_DATA_HOME, TMPDIR, the database, the port, STG_TLS=0
// (no second, HTTPS listener) and, with expose only, OSD_BIND=0.0.0.0.
// Without expose OSD binds to loopback, its default.
func (i Instance) Env(base []string, port int, expose bool) []string {
	set := map[string]string{
		"XDG_DATA_HOME": i.XDGDir(),
		"HOME":          i.HomeDir(),
		"TMPDIR":        i.TmpDir(),
		"STG_DB_PATH":   i.DBPath(),
		"STG_PORT":      strconv.Itoa(port),
		"STG_TLS":       "0",
	}
	if expose {
		set["OSD_BIND"] = "0.0.0.0"
	}
	if runtime.GOOS == "windows" {
		set["USERPROFILE"] = i.HomeDir()
		set["LOCALAPPDATA"] = i.XDGDir()
		set["TEMP"] = i.TmpDir()
		set["TMP"] = i.TmpDir()
	}
	var out []string
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if passEnv(k) {
			out = append(out, kv)
		}
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+set[k])
	}
	return out
}
