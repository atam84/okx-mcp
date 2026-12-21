// Package news stores public observations and their immutable revisions.
package news

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	model "github.com/atam84/okx-mcp/sdk/go/news"
	_ "modernc.org/sqlite"
)

type Store struct{ *sql.DB }

func Path(path string) (string, error) {
	if path == "" {
		path = os.Getenv("OKX_NEWS_DB")
	}
	if path == "" {
		base := os.Getenv("XDG_DATA_HOME")
		if !filepath.IsAbs(base) {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			base = filepath.Join(home, ".local", "share")
		}
		path = filepath.Join(base, "okx-mcp", "news", "news.db")
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("news database path must be absolute")
	}
	return filepath.Clean(path), nil
}

func Open(path string, write bool) (*Store, error) {
	path, err := Path(path)
	if err != nil {
		return nil, err
	}
	if st, e := os.Lstat(path); e == nil && !st.Mode().IsRegular() {
		return nil, errors.New("expected regular news database")
	}
	mode := "ro"
	if write {
		mode = "rw"
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e == nil {
			f.Close()
		} else if !os.IsExist(e) {
			return nil, e
		}
	}
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/"), RawQuery: "mode=" + mode + "&_pragma=busy_timeout(5000)&_pragma=trusted_schema(OFF)"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = initialize(db, write); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}
func initialize(db *sql.DB, write bool) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	// A misconfigured path must never turn an unrelated SQLite file into
	// a news database, including applications that also use user_version.
	var tables, own, app int
	if err := db.QueryRow("PRAGMA application_id").Scan(&app); err != nil {
		return err
	}
	if err := db.QueryRow("SELECT count(*), count(CASE WHEN name IN ('revisions','prices','unlocks','unlock_sources') THEN 1 END) FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%'").Scan(&tables, &own); err != nil {
		return err
	}
	// Schema 3 adds the two unlock tables, created by the first unlock
	// import only, so that news collection alone keeps schema 2.
	ownTables := map[int]int{0: 0, 1: 1, 2: 2, 3: 4}
	if want, ok := ownTables[version]; app != 0 && app != 0x4f4b584e || tables != own || !ok || own != want {
		return errors.New("not a supported OKX news database")
	}
	if version >= 1 {
		// Earlier news databases used no application ID.
		if _, err := db.Exec("SELECT id,source,url,title,event_ms,published_ms,received_ms,available_ms FROM revisions LIMIT 0"); err != nil {
			return errors.New("unrecognized news history")
		}
	}
	if version >= 2 {
		return nil
	}
	if !write {
		return errors.New("unsupported news schema")
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if version == 0 {
		_, err = tx.Exec(`CREATE TABLE revisions (
 id INTEGER PRIMARY KEY, source TEXT NOT NULL, url TEXT NOT NULL, title TEXT NOT NULL,
 event_ms INTEGER NOT NULL, published_ms INTEGER NOT NULL, received_ms INTEGER NOT NULL, available_ms INTEGER NOT NULL);
 CREATE INDEX by_revision ON revisions(source,url,available_ms DESC,id DESC);
 CREATE INDEX by_time ON revisions(available_ms DESC);
 PRAGMA user_version=1;`)
		if err != nil {
			return err
		}
	}
	_, err = tx.Exec(`CREATE TABLE prices(pair TEXT NOT NULL, close_ms INTEGER NOT NULL, price REAL NOT NULL, volume REAL NOT NULL, PRIMARY KEY(pair,close_ms)); PRAGMA application_id=0x4f4b584e; PRAGMA user_version=2;`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Save(ctx context.Context, items []model.Article) (int, error) {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	added := 0
	for _, a := range items {
		if err = a.Validate(); err != nil {
			return 0, err
		}
		var prev model.Article
		err = tx.QueryRowContext(ctx, `SELECT title,event_ms,published_ms,available_ms FROM revisions WHERE source=? AND url=? ORDER BY available_ms DESC,id DESC LIMIT 1`, a.Source, a.URL).Scan(&prev.Title, &prev.EventMS, &prev.PublishedMS, &prev.AvailableMS)
		if err == nil {
			if a.Title == prev.Title && a.EventMS == prev.EventMS && a.PublishedMS == prev.PublishedMS {
				continue
			}
			if a.AvailableMS < prev.AvailableMS {
				return 0, errors.New("out-of-order revision")
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO revisions(source,url,title,event_ms,published_ms,received_ms,available_ms) VALUES(?,?,?,?,?,?,?)`, a.Source, a.URL, a.Title, a.EventMS, a.PublishedMS, a.ReceivedMS, a.AvailableMS)
		if err != nil {
			return 0, err
		}
		added++
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return added, nil
}

// Latest resolves revisions before filtering. A later correction must never
// silently change the historical view.
func (s *Store) Latest(ctx context.Context, at int64, limit int) ([]model.Article, error) {
	if at <= 0 || limit < 1 || limit > 10000 {
		return nil, errors.New("invalid news query")
	}
	rows, err := s.QueryContext(ctx, `SELECT source,url,title,event_ms,published_ms,received_ms,available_ms FROM revisions r
 WHERE available_ms<=? AND id=(SELECT id FROM revisions WHERE source=r.source AND url=r.url AND available_ms<=? ORDER BY available_ms DESC,id DESC LIMIT 1)
 ORDER BY available_ms DESC,id DESC LIMIT ?`, at, at, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []model.Article{}
	for rows.Next() {
		var a model.Article
		if err = rows.Scan(&a.Source, &a.URL, &a.Title, &a.EventMS, &a.PublishedMS, &a.ReceivedMS, &a.AvailableMS); err != nil {
			return nil, err
		}
		if !a.KnownAt(at) {
			return nil, errors.New("invalid stored news item")
		}
		result = append(result, a)
	}
	return result, rows.Err()
}
