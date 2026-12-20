package pluginmanager

import (
	"errors"
	"io"
	"os"
	"unicode/utf8"
)

// Help only reads the optional bounded companion document of a catalog entry.
func (m Manager) Help(id string) (string, error) {
	c, err := m.Catalog()
	if err != nil {
		return "", err
	}
	e, err := c.Find(id)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(m.Dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	pkg, err := root.OpenRoot(e.Directory)
	if err != nil {
		return "", err
	}
	defer pkg.Close()
	f, err := openRegular(pkg, "SKILL.md", maxManifest, false)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxManifest+1))
	if err != nil || len(b) > maxManifest || !utf8.Valid(b) {
		return "", errors.New("invalid plugin documentation")
	}
	return string(b), nil
}
