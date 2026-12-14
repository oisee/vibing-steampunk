package osd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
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

// BinaryDir is where the pinned release binary for tag is cached.
func BinaryDir(root, tag string) string { return filepath.Join(root, tag) }

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// ValidName reports whether name is a safe instance directory name.
func ValidName(name string) error {
	if !nameRe.MatchString(name) || strings.Contains(name, "..") {
		return fmt.Errorf("osd: invalid instance name %q (letters, digits, '.', '_', '-'; at most 64)", name)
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
func (i Instance) LogPath() string   { return filepath.Join(i.Dir, "osd.log") }
func (i Instance) PidPath() string   { return filepath.Join(i.Dir, "osd.pid") }
func (i Instance) StatePath() string { return filepath.Join(i.Dir, "state.json") }

// Prepare creates the instance's directories.
func (i Instance) Prepare() error {
	for _, d := range []string{i.XDGDir(), i.HomeDir(), filepath.Dir(i.DBPath()), i.CwdDir()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// Wipe removes the instance directory (--fresh). It refuses any path that is
// not exactly one level below Root/instances, and a symlink in its place.
func (i Instance) Wipe() error {
	if err := guardWipe(i.Root, i.Dir); err != nil {
		return err
	}
	fi, err := os.Lstat(i.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("osd: refusing to wipe %s: not a plain directory", i.Dir)
	}
	return os.RemoveAll(i.Dir)
}

func guardWipe(root, dir string) error {
	if root == "" || !filepath.IsAbs(root) || !filepath.IsAbs(dir) {
		return fmt.Errorf("osd: refusing to wipe %q: paths must be absolute", dir)
	}
	parent := filepath.Join(filepath.Clean(root), "instances")
	rel, err := filepath.Rel(parent, filepath.Clean(dir))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) ||
		strings.ContainsRune(rel, filepath.Separator) || strings.ContainsRune(rel, '/') || ValidName(rel) != nil {
		return fmt.Errorf("osd: refusing to wipe %s: not an instance directory under %s", dir, parent)
	}
	return nil
}

// State is what `vsp osd up` records for status, env and down.
type State struct {
	Name    string    `json:"name"`
	PID     int       `json:"pid"`
	Port    int       `json:"port"`
	URL     string    `json:"url"`
	Tag     string    `json:"tag"`
	Binary  string    `json:"binary"`
	Layers  []string  `json:"layers,omitempty"`
	Started time.Time `json:"started"`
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

// Env builds the environment the binary runs with: base without tokens and
// SAP passwords, with HOME, XDG_DATA_HOME, the database and the port pointing
// into the instance. Layers come only from --layer, so OSD_LAYERS is dropped.
// STG_TLS=0 keeps OSD from opening its second, HTTPS listener, and
// STG_ADT_SID=OSD makes the system report the SID that SAP_EXPECT pins.
func (i Instance) Env(base []string, port int) []string {
	set := map[string]string{
		"XDG_DATA_HOME": i.XDGDir(),
		"HOME":          i.HomeDir(),
		"STG_DB_PATH":   i.DBPath(),
		"STG_PORT":      strconv.Itoa(port),
		"STG_TLS":       "0",
		// The ADT SID defaults to OS2 in the pinned release; vsp's printed
		// SAP_EXPECT pins OSD, so say so.
		"STG_ADT_SID": SID,
	}
	if runtime.GOOS == "windows" {
		set["USERPROFILE"] = i.HomeDir()
		set["LOCALAPPDATA"] = i.XDGDir()
	}
	var out []string
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if dropEnv(k) {
			continue
		}
		if _, ours := set[strings.ToUpper(k)]; ours {
			continue
		}
		out = append(out, kv)
	}
	for _, k := range []string{"XDG_DATA_HOME", "HOME", "STG_DB_PATH", "STG_PORT", "STG_TLS", "STG_ADT_SID", "USERPROFILE", "LOCALAPPDATA"} {
		if v, ok := set[k]; ok {
			out = append(out, k+"="+v)
		}
	}
	return out
}

func dropEnv(k string) bool {
	u := strings.ToUpper(k)
	switch u {
	case "GH_TOKEN", "GITHUB_TOKEN", "SAP_PASSWORD", "OSD_LAYERS":
		return true
	}
	return strings.HasPrefix(u, "VSP_") && strings.HasSuffix(u, "_PASSWORD")
}
