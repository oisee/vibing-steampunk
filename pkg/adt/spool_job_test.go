package adt

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func spoolPreviewClient(t *testing.T, reply func(string, int) string) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-CSRF-Token", "test-token")
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/sap/bc/adt/datapreview/freestyle" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		sql := string(body)
		if len(sql) > 250 || strings.ContainsAny(sql, "\r\n") {
			t.Errorf("expected a bounded single-line SQL body, got %d bytes: %q", len(sql), sql)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		limit, err := strconv.Atoi(r.URL.Query().Get("rowNumber"))
		if err != nil || limit < 1 {
			t.Errorf("invalid rowNumber: %q", r.URL.Query().Get("rowNumber"))
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, reply(sql, limit))
	}))
	t.Cleanup(server.Close)
	c := NewClient(server.URL, "TESTUSER", "unused")
	c.transport.setCSRFToken("test-token")
	return c
}

func TestSpoolRequestsByJobMergesCompleteBatches(t *testing.T) {
	const firstID = 910000001
	const lastID = firstID + 79
	// The equal timestamps span distant batches. A larger ID with an older
	// fraction, and a later time-of-day on an earlier date, must both rank lower.
	stamps := map[int]string{
		firstID:     "2026100201000098",
		firstID + 1: "2026100201000099",
		lastID - 2:  "2026100123595999",
		lastID - 1:  "2026100201000098",
		lastID:      "2026100201000090",
	}
	want := []int{firstID + 1, lastID - 1, firstID}
	var refs [][]string
	for id := lastID; id >= firstID; id-- {
		refs = append(refs, []string{fmt.Sprintf("%010d", id), "ZDEMO_JOB", "1"})
	}
	refs = append(refs, refs[0])
	name := func(id int) string { return fmt.Sprintf("SPOOL_%d_%s", id, strings.Repeat("X", 30)) }
	seen := map[int]int{}
	var selectionBatches, headerBatches int
	c := spoolPreviewClient(t, func(sql string, limit int) string {
		switch {
		case strings.Contains(sql, "FROM tbtcp"):
			// Escaping this 32-character name makes the TBTCP request exceed
			// RunQuery's normal wrapping threshold.
			if len(sql) <= 200 || limit != 5000 || !strings.Contains(sql, "jobname = '\u754c"+strings.Repeat("''", 31)+"' AND listident <> '0000000000'") {
				t.Errorf("unexpected job lookup with limit %d: %s", limit, sql)
			}
			return previewXML([]string{"LISTIDENT", "JOBNAME", "STEPCOUNT"}, refs...)
		case strings.Contains(sql, "FROM tst01"):
			headerBatches++
			var rows [][]string
			for _, id := range want {
				if strings.Contains(sql, "'"+name(id)+"'") {
					rows = append(rows, []string{name(id), "D", "42"})
				}
			}
			return previewXML([]string{"DNAME", "DSTOTYP", "DROWS"}, rows...)
		case strings.Contains(sql, "FROM tsp01"):
			_, in, ok := strings.Cut(sql, "rqident IN ( ")
			if !ok || !strings.HasSuffix(in, " )") {
				t.Errorf("missing spool IN clause: %s", sql)
				return previewXML(nil)
			}
			values := strings.Split(strings.TrimSuffix(in, " )"), ", ")
			if limit != len(values) {
				t.Errorf("rowNumber %d for %d keys", limit, len(values))
			}
			keysOnly := strings.HasPrefix(sql, "SELECT rqident, rqcretime FROM tsp01 WHERE ")
			if keysOnly {
				selectionBatches++
				for _, term := range []string{"rqowner = 'TESTUSER'", "rqtitle LIKE 'Night''s %'", "rq2name = 'ZDEMO_PROGRA'", "rqcretime >= '20261001000000'", "rqcretime <= '2026100223595999'"} {
					if !strings.Contains(sql, term+" AND ") {
						t.Errorf("missing filter %q in %s", term, sql)
					}
				}
			}
			var rows [][]string
			for _, value := range slices.Backward(values) {
				id, err := strconv.Atoi(value)
				if err != nil || id < firstID || id > lastID {
					t.Errorf("unexpected spool ID %q", value)
				}
				if keysOnly {
					seen[id]++
					if stamp, match := stamps[id]; match {
						rows = append(rows, []string{value, stamp})
					}
				} else {
					if !slices.Contains(want, id) {
						t.Errorf("loaded details outside global Top N: %d", id)
					}
					rows = append(rows, []string{value, stamps[id], name(id), "Test title"})
				}
			}
			if keysOnly {
				return previewXML([]string{"RQIDENT", "RQCRETIME"}, rows...)
			}
			return previewXML([]string{"RQIDENT", "RQCRETIME", "RQO1NAME", "RQTITLE"}, rows...)
		default:
			t.Errorf("unexpected SQL: %s", sql)
			return previewXML(nil)
		}
	})
	out, err := c.SpoolRequests(t.Context(), SpoolFilter{
		Job: "\u754c" + strings.Repeat("'", 31), Owner: " testuser ", Title: "Night's *", Program: "zdemo_program_long",
		From: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 10, 2, 23, 59, 59, 0, time.UTC), Limit: len(want),
	})
	if err != nil {
		t.Fatal(err)
	}
	if selectionBatches < 2 || headerBatches < 2 {
		t.Errorf("selection batches = %d, header batches = %d, want multiple of each", selectionBatches, headerBatches)
	}
	for id := firstID; id <= lastID; id++ {
		if seen[id] != 1 {
			t.Errorf("spool %d queried %d times, want once", id, seen[id])
		}
	}
	if len(out) != len(want) {
		t.Fatalf("got %d requests, want %d", len(out), len(want))
	}
	for i, r := range out {
		if r.Number != want[i] || r.Title != "Test title" || r.Storage != "D" || r.Lines != 42 || r.Job == nil || r.Job.Step != 1 {
			t.Errorf("request %d = %+v, want enriched spool %d", i, r, want[i])
		}
	}
}

func TestSpoolRequestsByJobRejectsCandidateLimitEvenWithDuplicateSpools(t *testing.T) {
	rows := make([][]string, 5000)
	for i := range rows {
		rows[i] = []string{"0000000042"}
	}
	c := spoolPreviewClient(t, func(sql string, limit int) string {
		if !strings.Contains(sql, "FROM tbtcp") || limit != len(rows) {
			t.Errorf("unexpected request with limit %d: %s", limit, sql)
			return previewXML(nil)
		}
		return previewXML([]string{"LISTIDENT"}, rows...)
	})
	out, err := c.SpoolRequests(t.Context(), SpoolFilter{Job: "ZDEMO_JOB", Limit: 1})
	if out != nil || err == nil || !strings.Contains(err.Error(), "incomplete") || !strings.Contains(err.Error(), "5000-row candidate limit") {
		t.Fatalf("got %v, %v, want incomplete-candidate error without requests", out, err)
	}
}

func TestSpoolRequestsByJobRejectsOversizedFilters(t *testing.T) {
	c := spoolPreviewClient(t, func(sql string, limit int) string {
		if !strings.Contains(sql, "FROM tbtcp") {
			t.Errorf("unexpected request: %s", sql)
		}
		return previewXML([]string{"LISTIDENT"}, []string{"0000000042"})
	})
	out, err := c.SpoolRequests(t.Context(), SpoolFilter{Job: "ZDEMO_JOB", Title: strings.Repeat("X", 250)})
	if out != nil || err == nil || !strings.Contains(err.Error(), "shorten the filters") {
		t.Fatalf("got %v, %v, want SQL budget error without requests", out, err)
	}
}

func TestSpoolRequestsByJobRejectsChangedDetails(t *testing.T) {
	c := spoolPreviewClient(t, func(sql string, limit int) string {
		switch {
		case strings.Contains(sql, "FROM tbtcp"):
			return previewXML([]string{"LISTIDENT"}, []string{"0000000042"})
		case strings.HasPrefix(sql, "SELECT rqident, rqcretime"):
			return previewXML([]string{"RQIDENT", "RQCRETIME"}, []string{"42", "2026100201000099"})
		default:
			return previewXML([]string{"RQIDENT", "RQCRETIME"}, []string{"42", "2026100201000098"})
		}
	})
	out, err := c.SpoolRequests(t.Context(), SpoolFilter{Job: "ZDEMO_JOB"})
	if out != nil || err == nil || !strings.Contains(err.Error(), "changed or disappeared") {
		t.Fatalf("got %v, %v, want inconsistent detail error without requests", out, err)
	}
}
