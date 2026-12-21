package mcpserver

import (
	"context"
	"os"
	"testing"

	"okx-mcp/internal/datastore"
)

// TestMain keeps every test away from the user's real data store, even one
// that forgets to isolate it.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "okx-mcp-data-")
	if err != nil {
		panic(err)
	}
	os.Setenv(datastore.Env, dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// isolateData gives the test its own legacy candle cache and data store.
func isolateData(t *testing.T) (cache, data string) {
	t.Helper()
	cache, data = t.TempDir(), t.TempDir()
	t.Setenv("OKX_CANDLES_DIR", cache)
	t.Setenv(datastore.Env, data)
	return cache, data
}

// openStore reads the store a server wrote, as another process would.
func openStore(t *testing.T, demo bool) *datastore.Store {
	t.Helper()
	s, err := datastore.Open(context.Background(), "", demo, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
