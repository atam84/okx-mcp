// Package news defines the offline contract between collectors and news plugins.
package news

import (
	"errors"
	"net/url"
	"strings"
	"unicode"
)

// Article timestamps are UTC Unix milliseconds. EventMS can describe a future
// scheduled event. The other three timestamps govern information availability.
type Article struct {
	Source      string `json:"source"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	EventMS     int64  `json:"event_ms,omitempty"`
	PublishedMS int64  `json:"published_ms"`
	ReceivedMS  int64  `json:"received_ms"`
	AvailableMS int64  `json:"available_ms"`
}

func (a Article) Validate() error {
	if a.PublishedMS <= 0 || a.ReceivedMS < a.PublishedMS || a.AvailableMS < a.ReceivedMS || a.EventMS < 0 {
		return errors.New("invalid news chronology")
	}
	u, err := url.Parse(a.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(a.URL) > 2048 {
		return errors.New("invalid source URL")
	}
	if strings.TrimSpace(a.Title) == "" || len(a.Title) > 1024 || strings.TrimSpace(a.Source) == "" || len(a.Source) > 80 || strings.IndexFunc(a.Source+a.Title, unicode.IsControl) >= 0 {
		return errors.New("invalid news metadata")
	}
	return nil
}

func (a Article) KnownAt(ms int64) bool { return a.Validate() == nil && ms >= a.AvailableMS }
