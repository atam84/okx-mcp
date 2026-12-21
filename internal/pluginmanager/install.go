package pluginmanager

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type InstallEntry struct {
	Entry
	Action        string `json:"action"`
	SourceVersion string `json:"source_version,omitempty"`
}

// Install imports one ID or all built packages. Selection and validation are
// identical for previews and real installs. No plugin is run or approved.
func (m Manager) Install(source, id string, dryRun bool) ([]InstallEntry, error) {
	if !filepath.IsAbs(source) || !filepath.IsAbs(m.Dir) {
		return nil, errors.New("plugin source and destination must be absolute directories")
	}
	if !dryRun {
		if err := os.MkdirAll(filepath.Dir(m.Policy), 0700); err != nil {
			return nil, err
		}
		lock := m.Policy + ".lock"
		if err := os.Mkdir(lock, 0700); err != nil {
			return nil, errors.New("plugin runner busy or approval lock unavailable")
		}
		defer os.Remove(lock)
	}
	candidates, err := Scan(source, m.Core)
	if err != nil {
		return nil, err
	}
	if id != "" {
		item, err := candidates.Find(id)
		if err != nil {
			return nil, err
		}
		candidates.Plugins = []Entry{item}
	}
	if len(candidates.Plugins) == 0 {
		return nil, fmt.Errorf("no plugin packages in %q, build them first", source)
	}
	installed, err := Scan(m.Dir, m.Core)
	if err != nil {
		return nil, err
	}
	policy, err := m.approvals()
	if err != nil {
		return nil, err
	}

	m.applyApprovals(&installed, policy)
	report := make([]InstallEntry, 0, len(candidates.Plugins))
	pending := make([]Entry, 0, len(candidates.Plugins))
candidate:
	for _, e := range candidates.Plugins {
		if err := e.Validate(); err != nil {
			return nil, fmt.Errorf("%q: %w", e.Directory, err)
		}
		if e.Directory != e.ID {
			return nil, fmt.Errorf("directory %q must match plugin ID %q", e.Directory, e.ID)
		}
		for _, other := range installed.Plugins {
			if other.ID == e.ID {
				if other.Directory != e.Directory || other.Validate() != nil {
					return nil, fmt.Errorf("conflicting installation of %s in %q", e.ID, other.Directory)
				}
				action := "unchanged"
				if other.manifestHash != e.manifestHash {
					action = "different"
				}
				report = append(report, InstallEntry{Entry: other, Action: action, SourceVersion: e.Version})
				continue candidate
			}
		}
		path := filepath.Join(m.Dir, e.ID)
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			if err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("destination already exists: %q", path)
		}
		// Reinstalling exactly the same package at a previously approved path
		// would silently restore its approval. Require explicit revocation first.
		if policy.Approved[e.ID] == m.pin(e) {
			return nil, fmt.Errorf("old approval for %s: run plugins disable %s first", e.ID, e.ID)
		}
		pending = append(pending, e)
		report = append(report, InstallEntry{Entry: e, Action: "install"})
	}
	if len(pending) == 0 {
		return report, nil
	}
	if dryRun {
		for _, e := range pending {
			if err := copyPackage(source, e, ""); err != nil {
				return nil, err
			}
		}
		return report, nil
	}
	if err := os.MkdirAll(m.Dir, 0700); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(m.Dir, ".install-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	for _, e := range pending {
		dest := filepath.Join(stage, e.ID)
		if err := os.Mkdir(dest, 0700); err != nil {
			return nil, err
		}
		if err := copyPackage(source, e, dest); err != nil {
			return nil, fmt.Errorf("%s: %w", e.ID, err)
		}
	}
	// Recheck the staged bytes before exposing any package under its final ID.
	staged, err := Scan(stage, m.Core)
	if err != nil {
		return nil, err
	}
	for _, e := range pending {
		item, err := staged.Find(e.ID)
		if err != nil || item.manifestHash != e.manifestHash || item.Validate() != nil {
			return nil, fmt.Errorf("package %s changed during installation", e.ID)
		}
	}
	for i, e := range pending {
		if err := os.Rename(filepath.Join(stage, e.ID), filepath.Join(m.Dir, e.ID)); err != nil {
			// Only move back directories published by this call.
			for _, prev := range pending[:i] {
				err = errors.Join(err, os.Rename(filepath.Join(m.Dir, prev.ID), filepath.Join(stage, prev.ID)))
			}
			return nil, err
		}
	}
	return report, nil
}

// Only install regular package files. An empty destination checks the same
// file list without writing anything.
func copyPackage(source string, e Entry, dest string) error {
	pkg, err := os.OpenRoot(filepath.Join(source, e.Directory))
	if err != nil {
		return err
	}
	defer pkg.Close()
	files := []string{e.Manifest.Executable, "manifest.json", "VERSION", "README.md", "README.fr.md", "SKILL.md", "LICENSE", "THIRD_PARTY_NOTICES.md"}
	for i, name := range files {
		limit, mode := int64(1<<20), os.FileMode(0600)
		if i == 0 {
			limit, mode = maxExecutable, 0700
		} else if strings.EqualFold(name, e.Manifest.Executable) {
			return fmt.Errorf("executable conflicts with package file %s", name)
		}
		file, err := openRegular(pkg, name, limit, false)
		if os.IsNotExist(err) && i >= 2 {
			continue
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if dest != "" {
			err = copyPluginFile(file, filepath.Join(dest, name), limit, mode)
		}
		file.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func copyPluginFile(src *os.File, path string, limit int64, mode os.FileMode) error {
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	n, err := io.Copy(dst, io.LimitReader(src, limit+1))
	if n > limit {
		err = errors.New("plugin file grew during installation")
	}
	return errors.Join(err, dst.Close())
}
