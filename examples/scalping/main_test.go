package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

func offline(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := run(args, &out, func() ([]okx.Ticker, error) { t.Fatal("unexpected network request"); return nil, nil }, time.Now)
	return out.String(), err
}

func TestHistorical(t *testing.T) {
	for size, accepted := range map[string]string{"100": "BTC ETH SOL", "500": "BTC SOL", "2000": ""} {
		out, err := offline(t, "--taille", size)
		if err != nil {
			t.Fatal(err)
		}
		for symbol, values := range map[string]string{"BTC": "0.0219 5952.05", "ETH": "0.0669 914.47", "SOL": "1.7414 6003.23"} {
			status := "rejet : niveau 1"
			if strings.Contains(accepted, symbol) {
				status = "à étudier"
			}
			if !strings.Contains(strings.Join(strings.Fields(out), " "), values+" "+status) {
				t.Fatal(size, out)
			}
		}
	}
	out, err := offline(t, "--json", "tickers.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"+4.040909 USDT", "+0.04040909 unité", "99.80010000 USDT", "-4.00 pb", "-0.2000 USDT", "XRP-USDT • pas de relevé"} {
		if !strings.Contains(out, key) {
			t.Fatal(out)
		}
	}
	out, err = offline(t, "--frais", "8,5", "--frais-vente", "10", "--proba", "70", "--paires", "btc-usdt,BTC-USDT")
	if err != nil || !strings.Contains(out, "+7.50 pb") || strings.Count(out, "BTC-USDT") != 2 || strings.Contains(out, "ETH-USDT") {
		t.Fatal(out, err)
	}
}

func TestValidateBeforeNetwork(t *testing.T) {
	for _, args := range [][]string{{"--paires", "BTC-USDT-SWAP"}, {"--taille", "0"}, {"--spread-max", "NaN"}, {"--json", "tickers.json"}, {"--frais", "10000"}, {"--frais-vente", "-1"}, {"--proba", "101"}, {"--achat", "0"}, {"--perte", "0"}} {
		if _, err := offline(t, append([]string{"--actualiser"}, args...)...); err == nil {
			t.Fatal(args)
		}
	}
}

func TestNoFallback(t *testing.T) {
	row := `{"instType":"SPOT","instId":"BTC-USDT","ts":"1","volCcy24h":"1","bidPx":"1","askPx":"2","bidSz":"2","askSz":"1"}`
	path := filepath.Join(t.TempDir(), "input.json")
	for _, rows := range []string{"", row + "," + row, strings.Replace(row, `"askPx":"2"`, `"askPx":"1"`, 1), strings.Replace(row, `,"askSz":"1"`, "", 1), "null", "bad"} {
		if err := os.WriteFile(path, []byte(`{"code":"0","data":[`+rows+`]}`), 0600); err != nil {
			t.Fatal(err)
		}
		if out, err := offline(t, "--json", path); err == nil || strings.Contains(out, "à étudier") {
			t.Fatal(out, err)
		}
	}
}

func TestPublicSource(t *testing.T) {
	rows, err := historical("")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(100, 0)
	for _, age := range []int64{-2001, -2000, 15000, 15001} {
		rows[0].Ts = okx.Text(strconv.FormatInt(now.UnixMilli()-age, 10))
		var out bytes.Buffer
		err := run([]string{"--actualiser"}, &out, func() ([]okx.Ticker, error) { return rows[:1], nil }, func() time.Time { return now })
		if (err == nil) != (age >= -2000 && age <= 15000) {
			t.Fatal(age, out.String(), err)
		}
	}
	failed := errors.New("offline")
	if err := run([]string{"--actualiser"}, &bytes.Buffer{}, func() ([]okx.Ticker, error) { return nil, failed }, time.Now); !errors.Is(err, failed) {
		t.Fatal(err)
	}
}
