package main

import (
	"context"

	"github.com/aethons-tools/cove/internal/jam"
)

// ticketReporter is a ticket session's POST /report reporter
// (jam.TicketReporter). It moves nothing itself: the report handler appends
// unit.reported, and wake-on's block of an unfinished session appends
// unit.blocked (jam.Intercom.UnitBlocker). Every unit is Jam's own, so a
// report needs nothing more.
type ticketReporter struct{}

// Report implements jam.TicketReporter.
func (ticketReporter) Report(context.Context, jam.Instance, jam.TicketReport) error { return nil }
