package kotlin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	// batchSize is the most queries OSV takes in one batch.
	batchSize = 1000
	// maxPages bounds the pages followed for one batch, so an answer that
	// always names another page ends as a failure.
	maxPages = 100
	// maxAnswer bounds one answer's size in bytes.
	maxAnswer = 32 << 20
	// attempts is how many times a request is sent while it fails in transport,
	// or OSV answers 429 or a server error.
	attempts       = 4
	requestTimeout = 30 * time.Second
)

// client talks to one OSV API. Its fields are parameters so a test can lower
// them.
type client struct {
	base string
	http *http.Client
	// retryDelay is the wait before the second attempt, doubled before each
	// one after it.
	retryDelay time.Duration
	batchSize  int
	maxAnswer  int64
}

func newClient(base string) client {
	return client{
		base:       strings.TrimSuffix(base, "/"),
		http:       &http.Client{Timeout: requestTimeout},
		retryDelay: time.Second,
		batchSize:  batchSize,
		maxAnswer:  maxAnswer,
	}
}

// coordinate is one Maven package at one version.
type coordinate struct {
	module, version string
}

type osvQuery struct {
	Package struct {
		Name      string `json:"name"`
		Ecosystem string `json:"ecosystem"`
	} `json:"package"`
	Version   string `json:"version"`
	PageToken string `json:"page_token,omitempty"`
}

type osvBatch struct {
	// Results holds one entry per query, in order. Entries are pointers
	// because a clean package is `{}` and a null one is no answer.
	Results []*struct {
		Vulns []struct {
			ID string `json:"id"`
		} `json:"vulns"`
		NextPageToken string `json:"next_page_token"`
	} `json:"results"`
}

// advisory is the subset of an OSV record lydite reads.
type advisory struct {
	ID        string   `json:"id"`
	Summary   string   `json:"summary"`
	Aliases   []string `json:"aliases"`
	Withdrawn string   `json:"withdrawn"`
	Affected  []struct {
		Package struct {
			Name string `json:"name"`
		} `json:"package"`
		Ranges []struct {
			Type   string `json:"type"`
			Events []struct {
				Fixed string `json:"fixed"`
			} `json:"events"`
		} `json:"ranges"`
	} `json:"affected"`
	DatabaseSpecific struct {
		// Severity is any, because each source database shapes its own.
		Severity any `json:"severity"`
	} `json:"database_specific"`
}

// fixed is every version the record says fixes module, in its order. A GIT
// range names commits, which no build declares.
func (a advisory) fixed(module string) []string {
	var out []string
	for _, affected := range a.Affected {
		if affected.Package.Name != module {
			continue
		}
		for _, r := range affected.Ranges {
			if r.Type == "GIT" {
				continue
			}
			for _, e := range r.Events {
				if e.Fixed != "" && !slices.Contains(out, e.Fixed) {
					out = append(out, e.Fixed)
				}
			}
		}
	}
	return out
}

// query returns the ids of the advisories against each coordinate, sorted. Any
// answer that does not cover every query is an error.
func (c client) query(ctx context.Context, coordinates []coordinate) (map[coordinate][]string, error) {
	ids := make(map[coordinate][]string, len(coordinates))
	for batch := range slices.Chunk(coordinates, c.batchSize) {
		if err := c.queryBatch(ctx, batch, ids); err != nil {
			return nil, err
		}
	}
	for at := range ids {
		slices.Sort(ids[at])
		ids[at] = slices.Compact(ids[at])
	}
	return ids, nil
}

// queryBatch adds one batch's answers to ids. A query whose result names a next
// page is sent again with its token until none does.
func (c client) queryBatch(ctx context.Context, batch []coordinate, ids map[coordinate][]string) error {
	tokens := make([]string, len(batch))
	for range maxPages {
		queries := make([]osvQuery, len(batch))
		for i, at := range batch {
			queries[i].Package.Name, queries[i].Package.Ecosystem = at.module, "Maven"
			queries[i].Version, queries[i].PageToken = at.version, tokens[i]
		}
		body, err := json.Marshal(map[string]any{"queries": queries})
		if err != nil {
			return err
		}
		var answer osvBatch
		if err := c.do(ctx, http.MethodPost, "/v1/querybatch", body, &answer); err != nil {
			return err
		}
		if len(answer.Results) != len(batch) {
			return fmt.Errorf("OSV answered %d results to %d queries", len(answer.Results), len(batch))
		}
		var next []coordinate
		var nextTokens []string
		for i, result := range answer.Results {
			if result == nil {
				return errors.New("OSV answered a query with a null result")
			}
			for _, v := range result.Vulns {
				if v.ID == "" {
					return errors.New("OSV named an advisory with no id")
				}
				ids[batch[i]] = append(ids[batch[i]], v.ID)
			}
			if result.NextPageToken != "" {
				next = append(next, batch[i])
				nextTokens = append(nextTokens, result.NextPageToken)
			}
		}
		if len(next) == 0 {
			return nil
		}
		batch, tokens = next, nextTokens
	}
	return fmt.Errorf("OSV still names another page after %d", maxPages)
}

// advisory reads one record.
func (c client) advisory(ctx context.Context, id string) (advisory, error) {
	var a advisory
	if err := c.do(ctx, http.MethodGet, "/v1/vulns/"+url.PathEscape(id), nil, &a); err != nil {
		return advisory{}, err
	}
	if a.ID != id {
		return advisory{}, fmt.Errorf("OSV answered advisory %q when asked for %q", a.ID, id)
	}
	return a, nil
}

// do sends one request and decodes its answer into out, sending it again after
// a failure to send it or read its answer, a 429 or a server error, until ctx
// is done. An answer over maxAnswer and a request that cannot be built fail at
// once.
func (c client) do(ctx context.Context, method, route string, body []byte, out any) error {
	delay := c.retryDelay
	for attempt := 1; ; attempt++ {
		status, data, again, err := c.send(ctx, method, route, body)
		switch {
		case err != nil:
			if !again || ctx.Err() != nil || attempt == attempts {
				return fmt.Errorf("OSV %s: %w (attempt %d)", route, err, attempt)
			}
		case status == http.StatusOK:
			if err := json.Unmarshal(data, out); err != nil {
				return fmt.Errorf("OSV %s: reading the answer: %w", route, err)
			}
			return nil
		case status != http.StatusTooManyRequests && status < 500 || attempt == attempts:
			return fmt.Errorf("OSV %s answered %d (attempt %d)", route, status, attempt)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay *= 2
	}
}

// send makes one attempt, returning the body of a 200 alone. again reports an
// error in transport or in reading the body, which another attempt may not meet.
func (c client) send(ctx context.Context, method, route string, body []byte) (status int, data []byte, again bool, err error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+route, bytes.NewReader(body))
	if err != nil {
		return 0, nil, false, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, true, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil, false, nil
	}
	data, err = io.ReadAll(io.LimitReader(resp.Body, c.maxAnswer+1))
	if err != nil {
		return 0, nil, true, err
	}
	if int64(len(data)) > c.maxAnswer {
		return 0, nil, false, fmt.Errorf("the answer is over %d bytes", c.maxAnswer)
	}
	return resp.StatusCode, data, false, nil
}
