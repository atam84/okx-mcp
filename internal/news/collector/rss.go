package collector

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/mail"
	"strings"
	"time"

	model "github.com/atam84/okx-mcp/sdk/go/news"
	"okx-mcp/internal/news"
)

func rss(source string) func([]byte, int64) ([]model.Article, error) {
	return func(raw []byte, now int64) ([]model.Article, error) {
		var data struct {
			XMLName xml.Name `xml:"rss"`
			Items   []struct {
				Title     string `xml:"title"`
				URL       string `xml:"link"`
				Published string `xml:"pubDate"`
			} `xml:"channel>item"`
		}
		if xml.Unmarshal(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), &data) != nil || len(data.Items) > 1000 {
			return nil, errors.New("invalid RSS feed")
		}
		var result []model.Article
		for _, i := range data.Items {
			t, err := mail.ParseDate(strings.TrimSpace(i.Published))
			if err != nil {
				return nil, errors.New("invalid RSS date")
			}
			a := model.Article{Title: strings.Join(strings.Fields(i.Title), " "), Source: source, URL: strings.TrimSpace(i.URL), PublishedMS: t.UnixMilli(), ReceivedMS: now, AvailableMS: now}
			if err = a.Validate(); err != nil {
				return nil, err
			}
			result = append(result, a)
		}
		return result, nil
	}
}

// Calendar never follows links or accepts a user-supplied observation time.
func Calendar(ctx context.Context, path string, raw []byte) (int, error) {
	var items []struct {
		Title     string    `json:"title"`
		URL       string    `json:"url"`
		Published time.Time `json:"published"`
		Event     time.Time `json:"event"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if len(raw) > 1<<20 || !json.Valid(raw) || dec.Decode(&items) != nil || len(items) == 0 {
		return 0, errors.New("invalid calendar file")
	}
	now := time.Now().UnixMilli()
	list := make([]model.Article, 0, len(items))
	for _, i := range items {
		a := model.Article{Source: "calendar", Title: i.Title, URL: i.URL, PublishedMS: i.Published.UnixMilli(), ReceivedMS: now, AvailableMS: now, EventMS: i.Event.UnixMilli()}
		if err := a.Validate(); err != nil {
			return 0, err
		}
		list = append(list, a)
	}
	s, err := news.Open(path, true)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	return s.Save(ctx, list)
}
