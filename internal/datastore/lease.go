package datastore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Lease is the exclusive right of one daemon to collect into a store. It
// lives in the database itself, so it works on every platform and a crashed
// daemon's lease expires instead of blocking forever.
type Lease struct {
	Owner     string    `json:"owner"`
	PID       int       `json:"pid"`
	Started   time.Time `json:"started"`
	Heartbeat time.Time `json:"heartbeat"`
	TTL       string    `json:"ttl"`
}

// Expired reports whether the holder stopped renewing it.
func (l Lease) Expired(now time.Time) bool {
	ttl, err := time.ParseDuration(l.TTL)
	return err != nil || now.Sub(l.Heartbeat) > ttl
}

// ErrLeaseHeld means another live daemon holds the lease.
var ErrLeaseHeld = errors.New("another okx-mcp daemon is collecting into this store")

func leaseKey(name string) string { return "lease:" + name }

// ReadLease returns the current lease, if any.
func (s *Store) ReadLease(ctx context.Context, name string) (*Lease, error) {
	raw, ok, err := s.Meta(ctx, leaseKey(name))
	if err != nil || !ok {
		return nil, err
	}
	var l Lease
	if err := json.Unmarshal([]byte(raw), &l); err != nil {
		return nil, fmt.Errorf("invalid %s lease", name)
	}
	return &l, nil
}

// AcquireLease takes or renews the lease for owner. It fails with
// ErrLeaseHeld while another owner's lease is still renewed.
func (s *Store) AcquireLease(ctx context.Context, name string, l Lease, now time.Time) error {
	if _, err := time.ParseDuration(l.TTL); err != nil || l.Owner == "" {
		return errors.New("lease needs an owner and a duration")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	err = tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key=?", leaseKey(name)).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		var held Lease
		if json.Unmarshal([]byte(raw), &held) == nil && held.Owner != l.Owner && !held.Expired(now) {
			return fmt.Errorf("%w (pid %d, last heartbeat %s)", ErrLeaseHeld, held.PID, held.Heartbeat.Format(time.RFC3339))
		}
		if held.Owner == l.Owner {
			l.Started = held.Started
		}
	}
	if l.Started.IsZero() {
		l.Started = now.UTC()
	}
	l.Heartbeat = now.UTC()
	value, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", leaseKey(name), string(value)); err != nil {
		return err
	}
	return tx.Commit()
}

// ReleaseLease removes the lease if owner still holds it.
func (s *Store) ReleaseLease(ctx context.Context, name, owner string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	if err = tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key=?", leaseKey(name)).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	var held Lease
	if json.Unmarshal([]byte(raw), &held) == nil && held.Owner == owner {
		if _, err = tx.ExecContext(ctx, "DELETE FROM meta WHERE key=?", leaseKey(name)); err != nil {
			return err
		}
	}
	return tx.Commit()
}
