// Package plugin implements a single offline JSON exchange on standard streams.
package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
)

const (
	Protocol  = "1.0"
	MaxInput  = 256 << 10
	MaxOutput = 1 << 20
)

type Request struct {
	Protocol string          `json:"protocol"`
	ID       string          `json:"id"`
	Data     json.RawMessage `json:"data"`
}

type Response struct {
	Protocol string          `json:"protocol"`
	ID       string          `json:"id"`
	Result   json.RawMessage `json:"result,omitempty"`
	Error    json.RawMessage `json:"error,omitempty"`
}

var validID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

func decode(raw []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	d.UseNumber()
	return d.Decode(v)
}

// Handle reads one request up to EOF. Only an application error produces a
// protocol error reply. Invalid envelopes and transport failures return errors.
func Handle[I, O any](r io.Reader, w io.Writer, id string, analyze func(I) (O, error)) error {
	raw, err := io.ReadAll(io.LimitReader(r, MaxInput+1))
	if err != nil {
		return err
	}
	var req Request
	if len(raw) > MaxInput || !validID.MatchString(id) || !ValidObject(raw, true) || decode(raw, &req) != nil ||
		req.Protocol != Protocol || req.ID != id || !ValidObject(req.Data, false) {
		return errors.New("invalid plugin request")
	}
	var data I
	if decode(req.Data, &data) != nil {
		return errors.New("invalid input data")
	}
	out := Response{Protocol: Protocol, ID: id}
	result, err := analyze(data)
	if err != nil {
		out.Error = json.RawMessage(`{"code":"analysis_failed","message":"analysis rejected the supplied data"}`)
	} else {
		out.Result, err = json.Marshal(result)
		if err != nil || len(out.Result) > MaxOutput || !ValidObject(out.Result, false) {
			return errors.New("invalid plugin result")
		}
	}
	b, err := json.Marshal(out)
	if err != nil || len(b)+1 > MaxOutput || !ValidObject(b, true) {
		return errors.New("invalid plugin response")
	}
	n, err := w.Write(append(b, '\n'))
	if err == nil && n != len(b)+1 {
		return io.ErrShortWrite
	}
	return err
}

// Main is the entry point for an independent executable. Do not log to stdout.
func Main[I, O any](id string, analyze func(I) (O, error)) {
	if Handle(os.Stdin, os.Stdout, id, analyze) != nil {
		os.Exit(1)
	}
}
