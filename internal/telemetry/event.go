// Package telemetry buffers redirect decisions and ships them to ClickHouse.
package telemetry

import (
	"net/netip"
	"time"
)

// Event is one redirect decision. It is a flat, fixed-size value so it can be
// copied into the ingest queue without allocating.
type Event struct {
	Timestamp time.Time

	Method    string
	Host      string
	Path      string
	Query     string
	UserAgent string
	Referer   string
	ClientIP  netip.Addr

	Country string
	Region  string
	City    string
	ASN     uint32

	// RulesEvaluated is the number of rule conditions executed before the
	// decision was reached.
	RulesEvaluated uint16
	MatchedRule    string
	// MatchedIndex is the position of the matched rule in the rule set, or -1
	// when nothing matched.
	MatchedIndex int32

	Status   uint16
	Location string

	// DurationNS is the wall time spent evaluating the rule set, in
	// nanoseconds. It excludes the telemetry hand-off itself.
	DurationNS uint32
}

// Sink receives evaluated events. Implementations must never block the caller.
type Sink interface {
	Record(e *Event)
	Close() error
}

// Discard is a Sink that drops everything.
type Discard struct{}

// Record implements Sink.
func (Discard) Record(*Event) {}

// Close implements Sink.
func (Discard) Close() error { return nil }
