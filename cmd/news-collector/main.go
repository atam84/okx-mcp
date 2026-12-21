// Command news-collector collects public feeds separately from the MCP server.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"okx-mcp/internal/news/collector"
	"os"
)

func main() {
	db := flag.String("db", "", "absolute SQLite path (default OKX_NEWS_DB or user data directory)")
	source := flag.String("source", "", "public source ID")
	list := flag.Bool("sources", false, "list approved sources")
	pages := flag.Int("pages", 1, "OKX announcement pages (1..20)")
	calendar := flag.Bool("calendar", false, "import a calendar JSON array from stdin")
	flag.Parse()
	if *list {
		for _, s := range collector.Sources() {
			fmt.Println(s)
		}
		return
	}
	var n int
	var err error
	if *calendar {
		if *source != "" || *pages != 1 {
			flag.Usage()
			os.Exit(2)
		}
		var raw []byte
		raw, err = io.ReadAll(io.LimitReader(os.Stdin, 1<<20+1))
		if err == nil {
			n, err = collector.Calendar(context.Background(), *db, raw)
		}
	} else {
		n, err = collector.SyncPages(context.Background(), *db, *source, *pages)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%d new revisions\n", n)
}
