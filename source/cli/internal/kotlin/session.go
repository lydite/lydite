package kotlin

import (
	"context"
	"fmt"
	"net/http/httptrace"
	"time"
)

// OSVBudget is the time every OSV request of one Session gets, together. Each
// request is bounded on its own, but they are sent one after another, across
// every component of a scan, so a slow OSV would otherwise hold a scan past its
// job's timeout and lose the whole report. A var so a test can shrink it.
var OSVBudget = 5 * time.Minute

// Session is what the checks of one scan share of OSV: the time left for its
// requests, and the answer to each advisory asked for, so none is asked for
// twice. Answers are kept by advisory id alone, so every check sharing one asks
// the same API. It is for checks run one at a time.
type Session struct {
	left    time.Duration
	records map[string]answer
}

// answer is one advisory, or why it could not be read. The failure is kept too:
// it outlasted the request's own retries, and sending it again for each
// component would spend the time the others need.
type answer struct {
	advisory advisory
	err      error
}

// NewSession has a whole OSVBudget left and no advisory read.
func NewSession() *Session {
	return &Session{left: OSVBudget, records: map[string]answer{}}
}

// advisories is every advisory against each coordinate, ordered by id. The time
// it takes comes out of what the session has left, and an error from a request
// that ran out of it names the budget.
//
// sent reports whether a connection was made, which is what a request is sent
// on: with none, as when the name does not resolve, nothing leaves the machine.
func (s *Session) advisories(ctx context.Context, osv client, coordinates []coordinate) (found map[coordinate][]advisory, sent bool, err error) {
	bounded, cancel := context.WithTimeout(ctx, s.left)
	defer cancel()
	start := time.Now()
	defer func() {
		s.left -= time.Since(start)
		if err != nil && bounded.Err() != nil && ctx.Err() == nil {
			err = fmt.Errorf("the OSV time budget of %v was spent: %w", OSVBudget, err)
		}
	}()
	traced := httptrace.WithClientTrace(bounded, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { sent = true },
	})
	ids, err := osv.query(traced, coordinates)
	if err != nil {
		return nil, sent, err
	}
	found = make(map[coordinate][]advisory, len(ids))
	for _, at := range coordinates {
		for _, id := range ids[at] {
			a, ok := s.records[id]
			if !ok {
				a.advisory, a.err = osv.advisory(bounded, id)
				s.records[id] = a
			}
			if a.err != nil {
				return nil, sent, a.err
			}
			found[at] = append(found[at], a.advisory)
		}
	}
	return found, sent, nil
}
