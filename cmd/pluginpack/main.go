// Command pluginpack checks a locally built package and writes a reproducible ZIP.
package main

import (
	"archive/zip"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"okx-mcp/internal/pluginmanager"
)

func main() {
	if len(os.Args) != 7 {
		fmt.Fprintln(os.Stderr, "usage: pluginpack DIR ID VERSION CORE TARGET OUTPUT.zip")
		os.Exit(2)
	}
	a := os.Args[1:]
	if err := pack(a[0], a[1], a[2], a[3], a[4], a[5]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func pack(dir, id, version, core, target, dest string) error {
	m, err := pluginmanager.ValidatePackage(dir, id, version, core, target)
	if err != nil {
		return err
	}
	src := filepath.Join(dir, id)
	info, err := buildinfo.ReadFile(filepath.Join(src, m.Executable))
	if err != nil {
		return err
	}
	settings := map[string]string{}
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	if m.Language != "Go" || settings["GOOS"]+"/"+settings["GOARCH"] != target || settings["CGO_ENABLED"] != "0" {
		return errors.New("expected a standalone Go executable for " + target)
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	success := false
	defer func() {
		if !success {
			out.Close()
			os.Remove(dest)
		}
	}()
	z := zip.NewWriter(out)
	for _, name := range []string{"manifest.json", m.Executable, "VERSION", "README.md", "SKILL.md", "README.fr.md", "LICENSE", "THIRD_PARTY_NOTICES.md"} {
		mode := os.FileMode(0644)
		if name == m.Executable {
			mode = 0755
		}
		optional := name == "LICENSE" || name == "README.fr.md" || name == "THIRD_PARTY_NOTICES.md"
		if err := add(z, dir, id+"/"+name, mode); err != nil && !(optional && os.IsNotExist(err)) {
			return err
		}
	}
	if err := z.Close(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	success = true
	return nil
}

func add(z *zip.Writer, dir, name string, mode os.FileMode) error {
	path := filepath.Join(dir, name)
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("expected a regular package file")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := &zip.FileHeader{Name: name, Method: zip.Deflate}
	h.SetMode(mode)
	w, err := z.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	return err
}
