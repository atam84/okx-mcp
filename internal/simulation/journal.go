package simulation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const maxRecordBytes = 8 << 20

type record struct {
	Version  int   `json:"version"`
	Sequence int   `json:"sequence"`
	Batch    Batch `json:"batch"`
}

func decode(r io.Reader, dst any) error {
	data, err := io.ReadAll(io.LimitReader(r, maxRecordBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxRecordBytes {
		return fmt.Errorf("paper batch exceeds 8 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err = dec.Decode(dst); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return fmt.Errorf("expected one JSON object")
	}
	return nil
}

func DecodeBatch(r io.Reader) (Batch, error) {
	var batch *Batch
	if err := decode(r, &batch); err != nil {
		return Batch{}, err
	}
	if batch == nil {
		return Batch{}, fmt.Errorf("expected a paper batch")
	}
	return *batch, nil
}

func recordName(seq int) string { return fmt.Sprintf("%012d.json", seq) }

// Publish a whole validated batch or nothing. Hard-link creation is
// exclusive: concurrent writers at the same sequence cannot overwrite
// one another. Unpublished temporary files never participate in replay.
func publish(dir string, rec record) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if len(data) > maxRecordBytes {
		return fmt.Errorf("encoded journal record exceeds 8 MiB")
	}
	f, err := os.CreateTemp(dir, ".paper-tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Link(f.Name(), filepath.Join(dir, recordName(rec.Sequence))); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("concurrent paper update, replay the same batch to retry")
		}
		return err
	}
	return syncJournal(dir)
}

// Paper replays immutable files in sequence. No input means read-only.
// A retry following an uncertain write is safe because IDs are checked
// against the entire committed prefix before any new event is applied.
func Paper(dir string, input *Batch) (BrokerReport, error) {
	var zero BrokerReport
	if input != nil && len(input.Events) > 1000 {
		return zero, fmt.Errorf("at most 1000 events per batch")
	}
	if input != nil && len(input.Initial) > 0 {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return zero, err
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return zero, err
	}
	var b *broker
	var initial []Allocation
	var markets []Market
	var limits *RiskLimits
	seq := 1
	for _, file := range files {
		if strings.HasPrefix(file.Name(), ".paper-tmp-") {
			continue
		}
		if file.Name() != recordName(seq) || !file.Type().IsRegular() {
			return zero, fmt.Errorf("unexpected file or journal gap, expected %s", recordName(seq))
		}
		f, err := os.Open(filepath.Join(dir, file.Name()))
		if err != nil {
			return zero, err
		}
		var rec record
		err = decode(f, &rec)
		f.Close()
		if err != nil {
			return zero, fmt.Errorf("%s: %w", file.Name(), err)
		}
		if rec.Version != 1 || rec.Sequence != seq || len(rec.Batch.Events) > 1000 {
			return zero, fmt.Errorf("invalid journal record %s", file.Name())
		}
		if seq == 1 {
			initial, markets = rec.Batch.Initial, rec.Batch.Markets
			limits = rec.Batch.Risk
			b, err = newBroker(initial, markets, limits)
			if err != nil {
				return zero, err
			}
		} else if rec.Batch.Risk != nil || len(rec.Batch.Initial) != 0 || len(rec.Batch.Markets) != 0 || len(rec.Batch.Events) == 0 {
			return zero, fmt.Errorf("unexpected configuration or empty journal record %s", file.Name())
		}
		fresh, err := b.appendEvents(rec.Batch.Events)
		if err != nil {
			return zero, fmt.Errorf("%s: %w", file.Name(), err)
		}
		if len(fresh) != len(rec.Batch.Events) {
			return zero, fmt.Errorf("duplicate journal entry in %s", file.Name())
		}
		seq++
	}
	if b == nil && input == nil {
		return zero, fmt.Errorf("empty paper journal")
	}
	if input != nil {
		rec := record{Version: 1, Sequence: seq}
		if b == nil {
			b, err = newBroker(input.Initial, input.Markets, input.Risk)
			if err != nil {
				return zero, err
			}
			rec.Batch.Risk = input.Risk
			rec.Batch.Initial, rec.Batch.Markets = input.Initial, input.Markets
		} else if (input.Risk != nil && (limits == nil || *limits != *input.Risk)) || (input.Initial != nil && !slices.Equal(initial, input.Initial)) || (input.Markets != nil && !slices.Equal(markets, input.Markets)) {
			return zero, fmt.Errorf("initial allocations, market rules and risk limits cannot change during replay")
		}
		rec.Batch.Events, err = b.appendEvents(input.Events)
		if err != nil {
			return zero, err
		}
		if seq == 1 || len(rec.Batch.Events) > 0 {
			if err = publish(dir, rec); err != nil {
				return zero, err
			}
		}
	}
	return b.report(), nil
}
