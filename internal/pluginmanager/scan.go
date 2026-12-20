package pluginmanager

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
)

const maxExecutable = 128 << 20

type Catalog struct {
	CoreVersion string  `json:"core_version"`
	Protocol    string  `json:"protocol"`
	Platform    string  `json:"platform"`
	Plugins     []Entry `json:"plugins"`
}

type Entry struct {
	Directory     string    `json:"directory"`
	ID            string    `json:"id"`
	Version       string    `json:"version"`
	Language      string    `json:"language"`
	Compatibility string    `json:"compatibility"`
	Status        string    `json:"status"`
	Reason        string    `json:"reason,omitempty"`
	Manifest      *Manifest `json:"-"`
	manifestHash  [sha256.Size]byte
}

// Scan returns a fresh snapshot. A missing installation is an empty catalog.
// Problems in one package must not suppress other plugins.
func Scan(dir, core string) (Catalog, error) {
	c := Catalog{CoreVersion: core, Protocol: Protocol, Platform: runtime.GOOS + "/" + runtime.GOARCH, Plugins: []Entry{}}
	if !filepath.IsAbs(dir) {
		return c, errors.New("plugins directory must be absolute")
	}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	defer root.Close()
	items, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return c, err
	}
	counts := map[string]int{}
	for _, item := range items {
		if !item.IsDir() {
			continue
		}
		e := inspect(root, item.Name(), c.CoreVersion, c.Platform)
		counts[e.ID]++
		c.Plugins = append(c.Plugins, e)
	}
	for i := range c.Plugins {
		e := &c.Plugins[i]
		if e.ID != "" && counts[e.ID] > 1 {
			e.Status, e.Reason = "Invalid", "duplicate plugin id"
		}
	}
	sort.SliceStable(c.Plugins, func(i, j int) bool { return c.Plugins[i].ID < c.Plugins[j].ID })
	return c, nil
}

func inspect(root *os.Root, dir, core, platform string) Entry {
	e := Entry{Directory: dir, Compatibility: "Unknown", Status: "Invalid"}
	pkg, err := root.OpenRoot(dir)
	if err != nil {
		e.Reason = "unreadable directory"
		return e
	}
	defer pkg.Close()
	f, err := openRegular(pkg, "manifest.json", maxManifest, false)
	if err != nil {
		e.Reason = "missing, unsafe or oversized manifest"
		return e
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxManifest+1))
	f.Close()
	if err != nil {
		e.Reason = "unreadable manifest"
		return e
	}
	m, err := parseManifest(raw)
	if err != nil {
		e.Reason = err.Error()
		return e
	}
	e.manifestHash = sha256.Sum256(raw)
	e.ID, e.Version, e.Language, e.Manifest = m.ID, m.Version, m.Language, &m
	e.Compatibility = "Compatible"
	e.Reason = m.incompatibility(core, platform)
	if e.Reason != "" {
		e.Compatibility = "Incompatible"
	}
	bin, err := openRegular(pkg, m.Executable, maxExecutable, m.Platform == platform && runtime.GOOS != "windows")
	if err != nil {
		e.Reason = "missing, unsafe or oversized executable"
		return e
	}
	defer bin.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(bin, maxExecutable+1))
	if err != nil || n > maxExecutable || hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		e.Reason = "executable checksum mismatch"
		return e
	}
	e.Status = "Disabled"
	return e
}

func openRegular(root *os.Root, name string, limit int64, executable bool) (*os.File, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit || executable && info.Mode().Perm()&0111 == 0 {
		return nil, errors.New("invalid file")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	if current, err := f.Stat(); err != nil || !os.SameFile(info, current) {
		f.Close()
		return nil, errors.New("file changed while opening")
	}
	return f, nil
}

// ValidatePackage checks a single cross-compiled package against the intended
// host. Runtime discovery always uses Scan with the actual host platform.
func ValidatePackage(dir, id, version, core, target string) (Manifest, error) {
	if !identifier.MatchString(id) || !platform.MatchString(target) {
		return Manifest{}, errors.New("invalid plugin ID or target")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Manifest{}, err
	}
	defer root.Close()
	e := inspect(root, id, core, target)
	if err := e.Validate(); err != nil {
		return Manifest{}, err
	}
	if e.ID != id || e.Version != version {
		return Manifest{}, errors.New("unexpected plugin identity or version")
	}
	return *e.Manifest, nil
}
