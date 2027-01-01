package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const traceRequestsPath = abapTracesPath + "/requests"

// traceProcessObjects are the objects that a kind of process can run.
var traceProcessObjects = map[string][]string{
	"HTTP":                {"URL"},
	"DIALOG":              {"TRANSACTION", "REPORT"},
	"BATCH":               {"REPORT"},
	"RFC":                 {"FUNCTION_MODULE"},
	"SHARED_OBJECTS_AREA": {"SHARED_OBJECTS_AREA"},
	"ANY":                 {"ANY", "URL", "TRANSACTION", "REPORT", "FUNCTION_MODULE", "SHARED_OBJECTS_AREA"},
}

// traceTypeIDs are the last parts of the URIs of process and object types, as SAP spells them.
var traceTypeIDs = map[string]string{
	"processtypes/SHARED_OBJECTS_AREA": "processtypes/sharedobjectsarea",
	"objecttypes/SHARED_OBJECTS_AREA":  "objecttypes/sharedobjectarea",
	"objecttypes/FUNCTION_MODULE":      "objecttypes/functionmodule",
}

func traceTypeURI(kind, name string) string {
	id := traceTypeIDs[kind+"/"+name]
	if id == "" {
		id = kind + "/" + strings.ToLower(name)
	}
	return abapTracesPath + "/" + id
}

// TraceRequest asks the system to record the next runs of a user with the ABAP profiler.
type TraceRequest struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	User        string `json:"user"` // whose runs are recorded
	ProcessType string `json:"processType"`
	ObjectType  string `json:"objectType"`
	Aggregated  bool   `json:"aggregated"`
	Created     string `json:"created"`
	Expires     string `json:"expires"`
	Executions  int    `json:"executions"` // runs to record
	Completed   int    `json:"completed"`  // runs recorded so far
	// Traces are the ids of the recorded traces.
	Traces []string `json:"traces,omitempty"`
}

// CreateTraceRequestOptions describes the runs to record. Zero values mean the defaults.
type CreateTraceRequestOptions struct {
	User        string // the logon user
	Description string // "vsp"
	ProcessType string // ANY
	ObjectType  string // the first one of the process type
	Executions  int    // 1
	Valid       time.Duration
	// NoAggregation keeps every call, for the call tree; the trace file fills quickly.
	NoAggregation bool
	SQLTrace      bool
}

// ListTraceRequests lists the trace requests of a user; of the logon user when empty.
func (c *Client) ListTraceRequests(ctx context.Context, user string) ([]TraceRequest, error) {
	if err := c.checkSafety(OpRead, "ListTraceRequests"); err != nil {
		return nil, err
	}
	if user == "" {
		user = c.config.Username
	}
	query := url.Values{}
	if user != "" {
		query.Set("user", strings.ToUpper(user))
	}
	resp, err := c.transport.Request(ctx, traceRequestsPath, &RequestOptions{
		Method: http.MethodGet,
		Query:  query,
		Accept: "application/atom+xml;type=feed",
	})
	if err != nil {
		return nil, fmt.Errorf("listing trace requests: %w", err)
	}
	return parseTraceRequests(resp.Body)
}

// CreateTraceRequest records the next runs that match opts.
func (c *Client) CreateTraceRequest(ctx context.Context, opts CreateTraceRequestOptions) ([]TraceRequest, error) {
	if err := c.checkSafety(OpCreate, "CreateTraceRequest"); err != nil {
		return nil, err
	}
	user := strings.ToUpper(opts.User)
	if user == "" {
		user = strings.ToUpper(c.config.Username)
	}
	if user == "" || c.config.Client == "" {
		return nil, fmt.Errorf("a trace request needs the user to record and the client of the connection")
	}
	process, object := strings.ToUpper(opts.ProcessType), strings.ToUpper(opts.ObjectType)
	if process == "" {
		process = "ANY"
	}
	objects, known := traceProcessObjects[process]
	if !known {
		return nil, fmt.Errorf("unknown process type %q: use HTTP, DIALOG, BATCH, RFC, SHARED_OBJECTS_AREA or ANY", process)
	}
	if object == "" {
		object = objects[0]
	}
	if !slices.Contains(objects, object) {
		return nil, fmt.Errorf("a %s process runs %s, not %q", process, strings.Join(objects, " or "), object)
	}
	description := opts.Description
	if description == "" {
		description = "vsp"
	}
	executions := max(opts.Executions, 1)
	valid := opts.Valid
	if valid <= 0 {
		valid = time.Hour
	}

	parameters, err := c.createTraceParameters(ctx, description, opts)
	if err != nil {
		return nil, err
	}
	resp, err := c.transport.Request(ctx, traceRequestsPath, &RequestOptions{
		Method: http.MethodPost,
		Query: url.Values{
			"server":            {"*"},
			"description":       {description},
			"traceUser":         {user},
			"traceClient":       {c.config.Client},
			"processType":       {traceTypeURI("processtypes", process)},
			"objectType":        {traceTypeURI("objecttypes", object)},
			"expires":           {time.Now().UTC().Add(valid).Format(time.RFC3339)},
			"maximalExecutions": {strconv.Itoa(executions)},
			"parametersId":      {parameters},
		},
		Accept: "application/atom+xml;type=feed",
	})
	if err != nil {
		return nil, fmt.Errorf("creating the trace request: %w", err)
	}
	return parseTraceRequests(resp.Body)
}

// createTraceParameters stores what to record and returns its URI. The size (KB) and time (s)
// limits are the ones Eclipse sends.
func (c *Client) createTraceParameters(ctx context.Context, description string, opts CreateTraceRequestOptions) (string, error) {
	var body strings.Builder
	body.WriteString(`<?xml version="1.0" encoding="UTF-8"?><trc:parameters xmlns:trc="http://www.sap.com/adt/runtime/traces/abaptraces">`)
	for _, p := range [][2]string{
		{"allMiscAbapStatements", "false"},
		{"allProceduralUnits", "true"},
		{"allInternalTableEvents", "false"},
		{"allDynproEvents", "false"},
		{"description", escapeXML(description)},
		{"aggregate", strconv.FormatBool(!opts.NoAggregation)},
		{"explicitOnOff", "false"},
		{"withRfcTracing", "false"},
		{"allSystemKernelEvents", "false"},
		{"sqlTrace", strconv.FormatBool(opts.SQLTrace)},
		{"allDbEvents", "true"},
		{"maxSizeForTraceFile", "30720"},
		{"maxTimeForTracing", "1800"},
	} {
		fmt.Fprintf(&body, `<trc:%s value="%s"></trc:%s>`, p[0], p[1], p[0])
	}
	body.WriteString(`</trc:parameters>`)

	resp, err := c.transport.Request(ctx, abapTracesPath+"/parameters", &RequestOptions{
		Method:      http.MethodPost,
		Body:        []byte(body.String()),
		ContentType: "application/xml",
	})
	if err != nil {
		return "", fmt.Errorf("storing the trace parameters: %w", err)
	}
	uri := resp.Headers.Get("Location")
	if uri == "" {
		return "", fmt.Errorf("storing the trace parameters: the answer has no Location")
	}
	return uri, nil
}

// DeleteTraceRequest deletes a trace request. Traces it has recorded stay.
func (c *Client) DeleteTraceRequest(ctx context.Context, id string) error {
	if err := c.checkSafety(OpDelete, "DeleteTraceRequest"); err != nil {
		return err
	}
	id = id[strings.LastIndex(id, "/")+1:]
	if key, err := url.PathUnescape(id); err == nil {
		id = key
	}
	if id == "" {
		return fmt.Errorf("the id of the trace request is required")
	}
	if _, err := c.transport.Request(ctx, traceRequestsPath+"/"+url.PathEscape(id), &RequestOptions{Method: http.MethodDelete}); err != nil {
		return fmt.Errorf("deleting trace request %s: %w", id, err)
	}
	return nil
}

func parseTraceRequests(body []byte) ([]TraceRequest, error) {
	var feed struct {
		Entries []struct {
			ID        string `xml:"id"`
			Published string `xml:"published"`
			Authors   []struct {
				Role string `xml:"role,attr"`
				Name string `xml:"name"`
			} `xml:"author"`
			Links []struct {
				Href string `xml:"href,attr"`
				Rel  string `xml:"rel,attr"`
			} `xml:"link"`
			Ext struct {
				Description string `xml:"description"`
				Aggregated  bool   `xml:"isAggregated"`
				Expires     string `xml:"expires"`
				Process     struct {
					ID string `xml:"processTypeId,attr"`
				} `xml:"processType"`
				Object struct {
					ID string `xml:"objectTypeId,attr"`
				} `xml:"object"`
				Executions struct {
					Maximal   int `xml:"maximal,attr"`
					Completed int `xml:"completed,attr"`
				} `xml:"executions"`
			} `xml:"extendedData"`
		} `xml:"entry"`
	}
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, fmt.Errorf("parsing trace requests: %w", err)
	}
	requests := make([]TraceRequest, 0, len(feed.Entries))
	for _, e := range feed.Entries {
		r := TraceRequest{
			ID:          e.ID[strings.LastIndex(e.ID, "/")+1:],
			Description: e.Ext.Description,
			ProcessType: e.Ext.Process.ID[strings.LastIndex(e.Ext.Process.ID, "/")+1:],
			ObjectType:  e.Ext.Object.ID[strings.LastIndex(e.Ext.Object.ID, "/")+1:],
			Aggregated:  e.Ext.Aggregated,
			Created:     e.Published,
			Expires:     e.Ext.Expires,
			Executions:  e.Ext.Executions.Maximal,
			Completed:   e.Ext.Executions.Completed,
		}
		for _, a := range e.Authors {
			if a.Role == "trace" {
				r.User = a.Name
			}
		}
		for _, l := range e.Links {
			if strings.HasSuffix(l.Rel, "/tracefile") {
				r.Traces = append(r.Traces, l.Href[strings.LastIndex(l.Href, "/")+1:])
			}
		}
		requests = append(requests, r)
	}
	return requests, nil
}
