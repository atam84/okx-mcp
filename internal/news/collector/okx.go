package collector

import (
	"encoding/json"
	"errors"
	model "github.com/atam84/okx-mcp/sdk/go/news"
	"strconv"
	"strings"
)

func announcements(raw []byte, received int64) ([]model.Article, error) {
	var res struct {
		Code string
		Data []struct {
			Details []struct{ Title, URL, PTime string }
		}
	}
	if json.Unmarshal(raw, &res) != nil || res.Code != "0" || len(res.Data) != 1 || res.Data[0].Details == nil {
		return nil, errors.New("invalid OKX announcements response")
	}
	var out []model.Article
	for _, item := range res.Data[0].Details {
		published, err := strconv.ParseInt(item.PTime, 10, 64)
		if err != nil {
			return nil, errors.New("invalid announcement time")
		}
		a := model.Article{Source: "okx", Title: strings.Join(strings.Fields(item.Title), " "), URL: item.URL, PublishedMS: published, ReceivedMS: received, AvailableMS: received}
		if err = a.Validate(); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}
