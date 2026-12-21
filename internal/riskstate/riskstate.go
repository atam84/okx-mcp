// Package riskstate keeps the drawdown guard's equity peak, one directory per
// account and environment. The MCP server raises the peak; only the terminal
// command can lower it, with confirmation and a journal entry.
package riskstate

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	peakFile    = "peak-usd"
	journalFile = "rebase.jsonl"
)

var decimal = regexp.MustCompile(`^[0-9]{1,20}(\.[0-9]{1,20})?$`)

// Account is an account's fingerprint: it names the account's local state
// without storing its UID.
func Account(demo bool, uid string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%t/%s", demo, uid))))
}

// Dir names an account's state directory under root.
func Dir(root string, demo bool, uid string) string {
	return filepath.Join(root, Account(demo, uid))
}

// Lock serializes peak updates for one account. A leftover lock blocks
// risk-increasing orders until it is removed, which fails closed.
func Lock(dir string) (func(), error) {
	lock := dir + ".lock"
	if err := os.Mkdir(lock, 0700); err != nil {
		return nil, err
	}
	return func() { os.Remove(lock) }, nil
}

// Positive parses a positive decimal such as an OKX equity value.
func Positive(name, text string) (*big.Rat, string, error) {
	t := strings.TrimSpace(text)
	n, ok := new(big.Rat).SetString(t)
	if !decimal.MatchString(t) || !ok || n.Sign() <= 0 {
		return nil, "", fmt.Errorf("%s must be a positive decimal number such as 0.01", name)
	}
	return n, t, nil
}

// ReadPeak returns the stored peak. A missing or corrupt file is an error:
// it must never reset the baseline.
func ReadPeak(dir string) (*big.Rat, string, error) {
	data, err := os.ReadFile(filepath.Join(dir, peakFile))
	if err != nil || len(data) > 64 {
		return nil, "", errors.New("unreadable peak")
	}
	return Positive("peak", string(data))
}

// WritePeak replaces the peak atomically in an existing directory.
func WritePeak(dir, raw string) error {
	if _, _, err := Positive("peak", raw); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".peak-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(raw); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, peakFile))
}

// Entry describes one stored peak. Account is the hashed directory name.
type Entry struct {
	Account string `json:"account_dir"`
	Peak    string `json:"peak_usd,omitempty"`
	Updated string `json:"peak_updated,omitempty"`
	Error   string `json:"error,omitempty"`
}

// List reads every stored peak without contacting OKX.
func List(root string) ([]Entry, error) {
	items, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return []Entry{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Entry{}
	for _, item := range items {
		if !item.IsDir() || len(item.Name()) != 64 {
			continue
		}
		dir := filepath.Join(root, item.Name())
		e := Entry{Account: item.Name()}
		if _, raw, err := ReadPeak(dir); err != nil {
			e.Error = err.Error()
		} else {
			e.Peak = raw
		}
		if info, err := os.Stat(filepath.Join(dir, peakFile)); err == nil {
			e.Updated = info.ModTime().UTC().Format(time.RFC3339)
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Account < out[j].Account })
	return out, nil
}

// Rebase records a manual baseline change.
type Rebase struct {
	At          string  `json:"at"`
	Environment string  `json:"environment"`
	Account     string  `json:"account_dir"`
	Previous    *string `json:"previous_peak_usd"`
	Peak        string  `json:"new_peak_usd"`
}

// Journal appends a rebase to root/rebase.jsonl (mode 0600).
func Journal(root string, r Rebase) error {
	f, err := os.OpenFile(filepath.Join(root, journalFile), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(r)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}
