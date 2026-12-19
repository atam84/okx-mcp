package export

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"okx-mcp/internal/portfolio"
)

func validateDirectory(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	stat, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !stat.IsDir() {
		return errors.New("output is not a directory")
	}
	if runtime.GOOS != "windows" && stat.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("output directory %q is accessible to other users; run chmod 700 on it", dir)
	}
	return nil
}

func secureWrite(path string, writer func(io.Writer) error) (err error) {
	// O_EXCL prevents overwriting an old snapshot and following a preexisting symlink.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	completed := false
	defer func() {
		if errClose := f.Close(); err == nil {
			err = errClose
		}
		if !completed || err != nil {
			_ = os.Remove(path)
		}
	}()
	if err = writer(f); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	completed = true
	return nil
}

func JSON(path string, snap portfolio.Snapshot) error {
	return secureWrite(path, func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(true)
		return enc.Encode(snap)
	})
}

// Avoid CSV / Excel formula evaluation on values originating from exchange data.
func safeCSV(s string) string {
	trimmed := strings.TrimLeft(s, " \t\r\n")
	if len(trimmed) > 0 && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + s
	}
	return s
}

func CSV(path string, snap portfolio.Snapshot) error {
	return secureWrite(path, func(w io.Writer) error {
		csvWriter := csv.NewWriter(w)
		header := []string{"generated_at", "scope", "asset", "available", "frozen", "quantity", "price_usdt", "value_usdt", "conversion_path", "valued"}
		if err := csvWriter.Write(header); err != nil {
			return err
		}
		for _, p := range snap.Positions {
			rate, value := "", ""
			if p.PriceUSDT != nil {
				rate = *p.PriceUSDT
			}
			if p.ValueUSDT != nil {
				value = *p.ValueUSDT
			}
			row := []string{snap.GeneratedAt.Format("2006-01-02T15:04:05Z07:00"), snap.Scope, p.Asset, p.Available, p.Frozen, p.Quantity, rate, value, strings.Join(p.ConversionPath, " -> "), fmt.Sprint(p.Valued)}
			for i := range row {
				row[i] = safeCSV(row[i])
			}
			if err := csvWriter.Write(row); err != nil {
				return err
			}
		}
		csvWriter.Flush()
		return csvWriter.Error()
	})
}

func Save(dir, format string, snap portfolio.Snapshot) ([]string, error) {
	if format != "json" && format != "csv" && format != "both" {
		return nil, errors.New("format must be json, csv, or both")
	}
	if err := validateDirectory(dir); err != nil {
		return nil, err
	}
	basename := snap.Scope + "-" + snap.GeneratedAt.UTC().Format("20060102T150405.000000000Z")
	paths := []string{}
	if format == "json" || format == "both" {
		path := filepath.Join(dir, basename+".json")
		if err := JSON(path, snap); err != nil {
			return paths, err
		}
		paths = append(paths, path)
	}
	if format == "csv" || format == "both" {
		path := filepath.Join(dir, basename+".csv")
		if err := CSV(path, snap); err != nil {
			return paths, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}
