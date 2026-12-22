// Package plugin implements a single offline JSON exchange on standard streams.
package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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
	// Market names the market data file, MarketFile, when the manifest
	// declares data_requests. It is absent otherwise.
	Market string `json:"market,omitempty"`
}

type Response struct {
	Protocol string          `json:"protocol"`
	ID       string          `json:"id"`
	Result   json.RawMessage `json:"result,omitempty"`
	Error    json.RawMessage `json:"error,omitempty"`
}

var validID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

// FieldError reports which input field an analysis rejected. Field is a path
// built from the input structure, such as theses[12].status_history[0].at,
// and Rule a short snake_case reason such as timestamp_required. Neither may
// carry input values: Handle sends the generic error when either is malformed.
type FieldError struct {
	Field string
	Rule  string
}

func (e FieldError) Error() string { return e.Rule + " at " + e.Field }

var (
	validField = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*(?:\[[0-9]{1,6}\]|\.[A-Za-z0-9_][A-Za-z0-9_-]*)*$`)
	validRule  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)
)

// Valid reports whether the field path and rule can cross the protocol.
func (e FieldError) Valid() bool {
	return len(e.Field) <= 200 && validField.MatchString(e.Field) && validRule.MatchString(e.Rule)
}

// Invalid returns a FieldError. The path is formatted with args, typically
// array indexes: Invalid("timestamp_required", "theses[%d].at", i).
func Invalid(rule, field string, args ...any) error {
	return FieldError{Field: fmt.Sprintf(field, args...), Rule: rule}
}

type errorReply struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
	Rule    string `json:"rule,omitempty"`
}

func reply(err error) json.RawMessage {
	r := errorReply{Code: "analysis_failed", Message: "analysis rejected the supplied data"}
	var field FieldError
	if errors.As(err, &field) && field.Valid() {
		r = errorReply{"invalid_field", "analysis rejected an input field", field.Field, field.Rule}
	}
	b, _ := json.Marshal(r)
	return b
}

func decode(raw []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	d.UseNumber()
	return d.Decode(v)
}

// Handle reads one request up to EOF. Only an application error produces a
// protocol error reply. Invalid envelopes and transport failures return errors.
func Handle[I, O any](r io.Reader, w io.Writer, id string, analyze func(I) (O, error)) error {
	return handle(r, w, id, false, func(_ Request, data I) (O, error) { return analyze(data) })
}

func handle[I, O any](r io.Reader, w io.Writer, id string, market bool, analyze func(Request, I) (O, error)) error {
	raw, err := io.ReadAll(io.LimitReader(r, MaxInput+1))
	if err != nil {
		return err
	}
	var req Request
	if len(raw) > MaxInput || !validID.MatchString(id) || !ValidObject(raw, true) || decode(raw, &req) != nil ||
		req.Protocol != Protocol || req.ID != id || !ValidObject(req.Data, false) || (req.Market != "") != market {
		return errors.New("invalid plugin request")
	}
	var data I
	if decode(req.Data, &data) != nil {
		return errors.New("invalid input data")
	}
	out := Response{Protocol: Protocol, ID: id}
	result, err := analyze(req, data)
	if err != nil {
		out.Error = reply(err)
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
