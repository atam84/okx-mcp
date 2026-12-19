// Package localdata stores private, versioned JSON documents.
package localdata

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func Read(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err = dec.Decode(v); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return fmt.Errorf("expected a single JSON document")
	}
	return nil
}

// Update serializes writers across processes, keeping the previous document
// visible until its complete replacement has been flushed.
func Update[T any](path string, change func(*T, bool) error) (T, error) {
	var v, zero T
	if path == "" {
		return zero, fmt.Errorf("missing file path")
	}
	lock := path + ".lock"
	if err := os.Mkdir(lock, 0700); err != nil {
		return zero, fmt.Errorf("cannot lock document: %w", err)
	}
	defer os.Remove(lock)
	st, err := os.Lstat(path)
	fresh := os.IsNotExist(err)
	if !fresh {
		if err != nil {
			return zero, err
		}
		if !st.Mode().IsRegular() {
			return zero, fmt.Errorf("regular file required")
		}
		if err = Read(path, &v); err != nil {
			return zero, err
		}
	}
	if err = change(&v, fresh); err != nil {
		return zero, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".okx-*")
	if err != nil {
		return zero, err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(v); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return zero, err
	}
	if closeErr != nil {
		return zero, closeErr
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return zero, err
	}
	return v, nil
}
