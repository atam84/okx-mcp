package pluginmanager

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func installManager(t *testing.T) Manager {
	t.Helper()
	root := t.TempDir()
	return Manager{Dir: filepath.Join(root, "plugins"), Policy: filepath.Join(root, "config", "plugins.json"), Core: "1.0.0-beta"}
}

func TestInstallPackages(t *testing.T) {
	m, source := installManager(t), t.TempDir()
	path := fixture(t, source, "alpha", "alpha", nil)
	fixture(t, source, "zulu", "zulu", nil)
	for _, name := range []string{"SKILL.md", "README.fr.md", "notes.private"} {
		if err := os.WriteFile(filepath.Join(path, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if items, err := m.Install(source, "", true); err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	for _, dir := range []string{m.Dir, filepath.Dir(m.Policy)} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatal("unexpected preview side effect", dir, err)
		}
	}
	if _, err := m.Install(source, "", false); err != nil {
		t.Fatal(err)
	}
	catalog, err := m.Catalog()
	if err != nil || len(catalog.Plugins) != 2 {
		t.Fatal(catalog, err)
	}
	for _, e := range catalog.Plugins {
		if e.Status != "Disabled" || e.Validate() != nil {
			t.Fatal(e)
		}
	}
	for _, name := range []string{"SKILL.md", "README.fr.md"} {
		b, err := os.ReadFile(filepath.Join(m.Dir, "alpha", name))
		if err != nil || string(b) != name {
			t.Fatal(name, err)
		}
	}
	for _, file := range []string{filepath.Join(m.Dir, "alpha", "notes.private"), m.Policy, m.Policy + ".lock"} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatal(file, err)
		}
	}
}

func TestInstallRejectsBatch(t *testing.T) {
	for _, failure := range []string{"tampered", "incompatible", "renamed", "linked guide", "existing ID", "occupied path"} {
		t.Run(failure, func(t *testing.T) {
			m, source := installManager(t), t.TempDir()
			fixture(t, source, "alpha", "alpha", nil)
			if err := os.Mkdir(m.Dir, 0700); err != nil {
				t.Fatal(err)
			}
			switch failure {
			case "renamed":
				fixture(t, source, "zulu", "another", nil)
			case "incompatible":
				fixture(t, source, "zulu", "zulu", func(m *Manifest) { m.CoreMin = "1.0.0" })
			default:
				path := fixture(t, source, "zulu", "zulu", nil)
				var err error
				switch failure {
				case "tampered":
					err = os.WriteFile(filepath.Join(path, "plugin"), []byte("tampered"), 0700)
				case "linked guide":
					if runtime.GOOS == "windows" {
						t.Skip("symlink permissions")
					}
					err = os.Symlink("manifest.json", filepath.Join(path, "SKILL.md"))
				case "existing ID":
					fixture(t, m.Dir, "other", "zulu", nil)
				case "occupied path":
					err = os.WriteFile(filepath.Join(m.Dir, "zulu"), []byte("keep"), 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, dry := range []bool{true, false} {
				if _, err := m.Install(source, "", dry); err == nil {
					t.Fatal("batch accepted", dry)
				}
			}
			entries, err := os.ReadDir(m.Dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if entry.Name() != "zulu" && entry.Name() != "other" {
					t.Fatal("partial installation", entry.Name())
				}
			}
			if failure == "occupied path" {
				if data, err := os.ReadFile(filepath.Join(m.Dir, "zulu")); err != nil || string(data) != "keep" {
					t.Fatal("overwritten", err)
				}
			}
			if items, err := m.Install(source, "alpha", false); err != nil || len(items) != 1 || items[0].ID != "alpha" {
				t.Fatal(items, err)
			}
		})
	}
}

func TestInstallPreventReapproval(t *testing.T) {
	m, source := installManager(t), t.TempDir()
	fixture(t, source, "alpha", "alpha", nil)
	if _, err := m.Install(source, "", false); err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled("alpha", true); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(m.Dir, m.Dir+".backup"); err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false} {
		if _, err := m.Install(source, "alpha", dry); err == nil || !strings.Contains(err.Error(), "plugins disable alpha") {
			t.Fatal("old approval ignored", err)
		}
	}
	if err := m.SetEnabled("alpha", false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Install(source, "", false); err != nil {
		t.Fatal(err)
	}
}

func TestInstallRepeatAndMixed(t *testing.T) {
	m, source := installManager(t), t.TempDir()
	fixture(t, source, "alpha", "alpha", nil)
	if _, err := m.Install(source, "", false); err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled("alpha", true); err != nil {
		t.Fatal(err)
	}
	fixture(t, source, "zulu", "zulu", nil)
	for _, dry := range []bool{true, false} {
		items, err := m.Install(source, "", dry)
		if err != nil || len(items) != 2 || items[0].Action != "unchanged" || items[0].Status != "Enabled" || items[1].Action != "install" {
			t.Fatal(items, err)
		}
	}
	other := t.TempDir()
	fixture(t, other, "alpha", "alpha", func(m *Manifest) { m.Version = "2.0.0" })
	items, err := m.Install(other, "", false)
	if err != nil || len(items) != 1 || items[0].Action != "different" {
		t.Fatal(items, err)
	}
	items, err = m.Install(source, "", false)
	if err != nil || len(items) != 2 || items[0].Status != "Enabled" || items[0].Action != "unchanged" || items[1].Action != "unchanged" {
		t.Fatal(items, err)
	}
	if err := os.WriteFile(filepath.Join(m.Dir, "alpha", "plugin"), []byte("tampered"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Install(source, "", true); err == nil {
		t.Fatal("invalid installation ignored")
	}
}
