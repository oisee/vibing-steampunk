package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// TraceParameters controls what an ABAP Profiler (SAT) trace records.
// Use DefaultCallTreeTraceParameters for a non-aggregated call tree with
// database accesses (required for GetTrace tool_type="statements").
type TraceParameters struct {
	Description        string `json:"description,omitempty"`
	Aggregate          bool   `json:"aggregate"`
	ProceduralUnits    bool   `json:"proceduralUnits"`
	DBEvents           bool   `json:"dbEvents"`
	InternalTables     bool   `json:"internalTables,omitempty"`
	DynproEvents       bool   `json:"dynproEvents,omitempty"`
	SystemKernelEvents bool   `json:"systemKernelEvents,omitempty"`
	MiscStatements     bool   `json:"miscStatements,omitempty"`
	MemoryConsumption  bool   `json:"memoryConsumption,omitempty"`
	RFCTracing         bool   `json:"rfcTracing"`
	MaxSizeMB          int    `json:"maxSizeMB,omitempty"`
	MaxMinutes         int    `json:"maxMinutes,omitempty"`
}

// DefaultCallTreeTraceParameters returns a parameter set that records the
// non-aggregated procedural call tree, database accesses, and RFC calls.
func DefaultCallTreeTraceParameters(description string) TraceParameters {
	return TraceParameters{
		Description:     description,
		Aggregate:       false,
		ProceduralUnits: true,
		DBEvents:        true,
		RFCTracing:      true,
		MaxSizeMB:       30,
		MaxMinutes:      30,
	}
}

// TraceRequestOptions configures a new SAT trace request armed on SAP.
type TraceRequestOptions struct {
	Description  string
	ObjectType   string // any, report, functionmodule, transaction, url
	ObjectName   string // ABAP object name or URL path (for objectType="url")
	ProcessType  string // any, dialog, batch, rfc, http
	User         string // defaults to authenticated ADT user
	Client       string // defaults to authenticated ADT client
	Server       string // "" or "null" for current server, "*" for all servers
	MaxRuns      int    // defaults to 1
	Expires      time.Time
	ParametersID string           // optional pre-registered parametersId
	Parameters   *TraceParameters // if set (and ParametersID empty), registered first via POST /parameters
}

// TraceRequestInfo describes an armed SAT trace request returned by SAP.
type TraceRequestInfo struct {
	ID                  string   `json:"id"`
	URI                 string   `json:"uri"`
	Title               string   `json:"title,omitempty"`
	Author              string   `json:"author,omitempty"`
	User                string   `json:"user,omitempty"`
	Client              string   `json:"client,omitempty"`
	ObjectName          string   `json:"objectName,omitempty"`
	ObjectType          string   `json:"objectType,omitempty"`
	ProcessType         string   `json:"processType,omitempty"`
	Server              string   `json:"server,omitempty"`
	MaxExecutions       int      `json:"maxExecutions,omitempty"`
	CompletedExecutions int      `json:"completedExecutions,omitempty"`
	Expires             string   `json:"expires,omitempty"`
	Published           string   `json:"published,omitempty"`
	ParametersID        string   `json:"parametersId,omitempty"`
	Aggregated          bool     `json:"aggregated"`
	TraceIDs            []string `json:"traceIds,omitempty"`
}

var validTraceObjectTypes = map[string]bool{
	"any":            true,
	"report":         true,
	"functionmodule": true,
	"transaction":    true,
	"url":            true,
}

var validTraceProcessTypes = map[string]bool{
	"any":    true,
	"dialog": true,
	"batch":  true,
	"rfc":    true,
	"http":   true,
}

// NormalizeTraceRequestID accepts a bare request key (e.g. "6,20261216103344"
// or its percent-encoded form "6%2c20261216103344") or its full ADT path and
// returns the unescaped bare key, rejecting path traversal or unexpected characters.
func NormalizeTraceRequestID(s string) (string, error) {
	id := strings.TrimSpace(s)
	if i := strings.Index(id, "abaptraces/requests/"); i >= 0 {
		id = id[i+len("abaptraces/requests/"):]
	}
	if i := strings.IndexAny(id, "/#?"); i >= 0 {
		id = id[:i]
	}
	if id == "" {
		return "", fmt.Errorf("no trace request id in %q", s)
	}
	if unescaped, err := url.PathUnescape(id); err == nil {
		id = unescaped
	}
	if id == "" || strings.Contains(id, "..") {
		return "", fmt.Errorf("trace request id %q: invalid id", id)
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r == '-' || r == '_' || r == ',' || r == '.') {
			return "", fmt.Errorf("trace request id %q: unexpected character %q", id, r)
		}
	}
	return id, nil
}

// CreateTraceParameters registers a SAT trace parameter set via ADT and returns
// its Location URI / parametersId for use in CreateTraceRequest.
func (c *Client) CreateTraceParameters(ctx context.Context, p TraceParameters) (string, error) {
	if err := c.checkMutation(ctx, MutationContext{
		Op:      OpCreate,
		OpName:  "CreateTraceParameters",
		Surface: SurfaceTrace,
	}); err != nil {
		return "", err
	}
	body := renderTraceParametersXML(p)
	resp, err := c.transport.Request(ctx, abapTracesPath+"/parameters", &RequestOptions{
		Method:      http.MethodPost,
		ContentType: "application/xml",
		Accept:      "*/*",
		Body:        []byte(body),
	})
	if err != nil {
		return "", fmt.Errorf("creating trace parameters: %w", err)
	}
	loc := strings.TrimSpace(resp.Headers.Get("Location"))
	if loc == "" {
		return "", fmt.Errorf("SAP accepted trace parameters but returned no Location header")
	}
	return loc, nil
}

// CreateTraceRequest arms a SAT runtime trace request on SAP. When Parameters
// is provided (or neither Parameters nor ParametersID is set), it registers a
// trace parameter set first so non-aggregated call trees can be captured.
func (c *Client) CreateTraceRequest(ctx context.Context, opts TraceRequestOptions) (*TraceRequestInfo, error) {
	if err := c.checkMutation(ctx, MutationContext{
		Op:      OpCreate,
		OpName:  "CreateTraceRequest",
		Surface: SurfaceTrace,
	}); err != nil {
		return nil, err
	}

	objType := strings.ToLower(strings.TrimSpace(opts.ObjectType))
	if objType == "" {
		objType = "any"
	}
	if !validTraceObjectTypes[objType] {
		return nil, fmt.Errorf("unknown trace object_type %q: use any, report, functionmodule, transaction or url", opts.ObjectType)
	}

	procType := strings.ToLower(strings.TrimSpace(opts.ProcessType))
	if procType == "" {
		procType = "any"
	}
	if !validTraceProcessTypes[procType] {
		return nil, fmt.Errorf("unknown trace process_type %q: use any, dialog, batch, rfc or http", opts.ProcessType)
	}

	maxRuns := opts.MaxRuns
	if maxRuns <= 0 {
		maxRuns = 1
	}

	expires := opts.Expires
	if expires.IsZero() {
		expires = time.Now().UTC().Add(30 * time.Minute)
	}

	user := strings.ToUpper(strings.TrimSpace(opts.User))
	if user == "" && c.config != nil {
		user = strings.ToUpper(strings.TrimSpace(c.config.Username))
	}
	clientNum := strings.TrimSpace(opts.Client)
	if clientNum == "" && c.config != nil {
		clientNum = strings.TrimSpace(c.config.Client)
	}

	objName := strings.TrimSpace(opts.ObjectName)
	if objType != "url" {
		objName = strings.ToUpper(objName)
	}

	desc := strings.TrimSpace(opts.Description)
	if desc == "" {
		if objName != "" {
			desc = "vsp " + objName
		} else {
			desc = "vsp trace"
		}
	}

	serverName := strings.TrimSpace(opts.Server)
	if serverName == "" {
		serverName = "null"
	}

	paramsID := strings.TrimSpace(opts.ParametersID)
	aggregated := false
	if paramsID == "" {
		p := DefaultCallTreeTraceParameters(desc)
		if opts.Parameters != nil {
			p = *opts.Parameters
			if strings.TrimSpace(p.Description) == "" {
				p.Description = desc
			}
		}
		aggregated = p.Aggregate
		id, err := c.CreateTraceParameters(ctx, p)
		if err != nil {
			return nil, err
		}
		paramsID = id
	}

	q := url.Values{}
	q.Set("description", desc)
	q.Set("objectType", abapTracesPath+"/objecttypes/"+objType)
	q.Set("objectName", objName)
	q.Set("processType", abapTracesPath+"/processtypes/"+procType)
	q.Set("traceUser", user)
	q.Set("traceClient", clientNum)
	q.Set("server", serverName)
	q.Set("maximalExecutions", strconv.Itoa(maxRuns))
	q.Set("expires", expires.UTC().Format("2006-01-02T15:04:05Z"))
	if paramsID != "" {
		q.Set("parametersId", paramsID)
	}

	resp, err := c.transport.Request(ctx, abapTracesPath+"/requests?"+q.Encode(), &RequestOptions{
		Method: http.MethodPost,
		Accept: "application/atom+xml;type=feed",
	})
	if err != nil {
		return nil, fmt.Errorf("creating trace request: %w", err)
	}

	reqs, err := parseTraceRequestsFeed(resp.Body)
	if err != nil {
		return nil, err
	}
	if len(reqs) == 0 {
		return nil, fmt.Errorf("SAP accepted the trace request but returned no request entry")
	}

	// SAP returns the feed of armed requests for this user. Identify the newly
	// created entry without guessing from timestamps:
	//   1. Exact Location response header match
	//   2. Unique registered parametersId match (if echoed)
	//   3. Unambiguous single-entry feed (no other armed requests exist)
	// Otherwise fail closed rather than returning someone else's request.
	created, err := selectCreatedTraceRequest(reqs, resp.Headers.Get("Location"), paramsID)
	if err != nil {
		return nil, err
	}
	if created.ObjectName == "" {
		created.ObjectName = objName
	}
	if created.ObjectType == "" {
		created.ObjectType = objType
	}
	if created.ProcessType == "" {
		created.ProcessType = procType
	}
	if created.User == "" {
		created.User = user
	}
	if created.Client == "" {
		created.Client = clientNum
	}
	if created.MaxExecutions == 0 {
		created.MaxExecutions = maxRuns
	}
	if created.ParametersID == "" {
		created.ParametersID = paramsID
	}
	if !created.Aggregated {
		created.Aggregated = aggregated
	}
	return &created, nil
}

// ListTraceRequests lists armed, not-yet-expired SAT trace requests.
// When user is non-empty, SAP filters by admin user (supports '*' wildcards).
func (c *Client) ListTraceRequests(ctx context.Context, user string) ([]TraceRequestInfo, error) {
	body, err := c.ListTraceRequestsRaw(ctx, user)
	if err != nil {
		return nil, err
	}
	return parseTraceRequestsFeed(body)
}

// ListTraceRequestsRaw returns the raw Atom XML feed of armed trace requests.
func (c *Client) ListTraceRequestsRaw(ctx context.Context, user string) ([]byte, error) {
	endpoint := abapTracesPath + "/requests"
	if u := strings.TrimSpace(user); u != "" {
		q := url.Values{}
		q.Set("user", u)
		endpoint += "?" + q.Encode()
	}
	resp, err := c.transport.Request(ctx, endpoint, &RequestOptions{
		Method: http.MethodGet,
		Accept: "application/atom+xml;type=feed",
	})
	if err != nil {
		return nil, fmt.Errorf("listing trace requests: %w", err)
	}
	return resp.Body, nil
}

// DeleteTraceRequest disarms an armed SAT trace request.
func (c *Client) DeleteTraceRequest(ctx context.Context, requestID string) error {
	if err := c.checkMutation(ctx, MutationContext{
		Op:      OpDelete,
		OpName:  "DeleteTraceRequest",
		Surface: SurfaceTrace,
	}); err != nil {
		return err
	}
	id, err := NormalizeTraceRequestID(requestID)
	if err != nil {
		return err
	}
	// SAP encodes commas in request keys (e.g. "6,20261216103344" -> "6%2c20261216103344").
	escaped := strings.ReplaceAll(url.PathEscape(id), ",", "%2c")
	_, err = c.transport.Request(ctx, abapTracesPath+"/requests/"+escaped, &RequestOptions{
		Method: http.MethodDelete,
	})
	if err != nil {
		return fmt.Errorf("deleting trace request %s: %w", id, err)
	}
	return nil
}

// DeleteTrace deletes a recorded SAT trace file from SAP.
func (c *Client) DeleteTrace(ctx context.Context, traceID string) error {
	if err := c.checkMutation(ctx, MutationContext{
		Op:      OpDelete,
		OpName:  "DeleteTrace",
		Surface: SurfaceTrace,
	}); err != nil {
		return err
	}
	id, err := NormalizeTraceID(traceID)
	if err != nil {
		return err
	}
	_, err = c.transport.Request(ctx, abapTracesPath+"/"+id, &RequestOptions{
		Method: http.MethodDelete,
	})
	if err != nil {
		return fmt.Errorf("deleting trace %s: %w", id, err)
	}
	return nil
}

func renderTraceParametersXML(p TraceParameters) string {
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	sb.WriteString(`<trc:parameters xmlns:trc="http://www.sap.com/adt/runtime/traces/abaptraces">` + "\n")
	el := func(name, value string) {
		fmt.Fprintf(&sb, "  <trc:%s value=\"%s\"/>\n", name, value)
	}
	boolStr := func(v bool) string {
		if v {
			return "true"
		}
		return "false"
	}
	el("aggregate", boolStr(p.Aggregate))
	el("explicitOnOff", "false")
	el("withRfcTracing", boolStr(p.RFCTracing))
	el("allProceduralUnits", boolStr(p.ProceduralUnits))
	el("allDbEvents", boolStr(p.DBEvents))
	el("allInternalTableEvents", boolStr(p.InternalTables))
	el("allDynproEvents", boolStr(p.DynproEvents))
	el("allSystemKernelEvents", boolStr(p.SystemKernelEvents))
	el("allMiscAbapStatements", boolStr(p.MiscStatements))
	el("withMemoryConsumption", boolStr(p.MemoryConsumption))
	if p.MaxSizeMB > 0 {
		// SAP ADT expects maxSizeForTraceFile in kilobytes (e.g. 30 MB = 30720 KB).
		el("maxSizeForTraceFile", strconv.Itoa(p.MaxSizeMB*1024))
	}
	if p.MaxMinutes > 0 {
		// SAP ADT expects maxTimeForTracing in seconds (e.g. 30 min = 1800 s).
		el("maxTimeForTracing", strconv.Itoa(p.MaxMinutes*60))
	}
	if strings.TrimSpace(p.Description) != "" {
		el("description", escapeXML(strings.TrimSpace(p.Description)))
	}
	sb.WriteString(`</trc:parameters>`)
	return sb.String()
}

type traceRequestAuthorXML struct {
	Role string `xml:"role,attr"`
	Name string `xml:"name"`
}

type traceRequestLinkXML struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
}

type traceRequestClientXML struct {
	Role  string `xml:"role,attr"`
	Value string `xml:",chardata"`
}

// traceRequestEntryXML matches the Atom feed entry emitted by SAP's
// CL_ATRADT_TRACES_RES_REQUESTS + ATRADT_REQUEST (fixture in
// testdata/abaptraces-requests.v758.xml).
type traceRequestEntryXML struct {
	ID        string                  `xml:"id"`
	Title     string                  `xml:"title"`
	Published string                  `xml:"published"`
	Authors   []traceRequestAuthorXML `xml:"author"`
	Links     []traceRequestLinkXML   `xml:"link"`
	Ext       struct {
		Host        string                  `xml:"host"`
		Server      string                  `xml:"server"`
		Clients     []traceRequestClientXML `xml:"client"`
		Description string                  `xml:"description"`
		Expires     string                  `xml:"expires"`
		Expiration  string                  `xml:"expiration"`
		ProcessType struct {
			ID string `xml:"processTypeId,attr"`
		} `xml:"processType"`
		Object struct {
			TypeID string `xml:"objectTypeId,attr"`
			Name   string `xml:",chardata"`
		} `xml:"object"`
		Executions struct {
			Maximal   int `xml:"maximal,attr"`
			Completed int `xml:"completed,attr"`
		} `xml:"executions"`
		ParametersID string `xml:"parametersId"`
		IsAggregated bool   `xml:"isAggregated"`
	} `xml:"extendedData"`
}

func (e traceRequestEntryXML) toRequestInfo() TraceRequestInfo {
	id, err := NormalizeTraceRequestID(e.ID)
	if err != nil {
		id = strings.TrimSpace(e.ID)
		if idx := strings.LastIndex(id, "/"); idx >= 0 {
			id = id[idx+1:]
		}
	}

	var author, user string
	for _, a := range e.Authors {
		name := strings.TrimSpace(a.Name)
		if name == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(a.Role)) {
		case "admin":
			author = name
		case "trace":
			user = name
		default:
			if author == "" {
				author = name
			}
		}
	}

	var client string
	for _, c := range e.Ext.Clients {
		val := strings.TrimSpace(c.Value)
		if val == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(c.Role), "trace") {
			client = val
			break
		}
		if client == "" {
			client = val
		}
	}

	srv := strings.TrimSpace(e.Ext.Server)
	if srv == "" {
		srv = strings.TrimSpace(e.Ext.Host)
	}
	exp := strings.TrimSpace(e.Ext.Expires)
	if exp == "" {
		exp = strings.TrimSpace(e.Ext.Expiration)
	}
	objType := strings.TrimSpace(e.Ext.Object.TypeID)
	if idx := strings.LastIndex(objType, "/"); idx >= 0 {
		objType = objType[idx+1:]
	}
	procType := strings.TrimSpace(e.Ext.ProcessType.ID)
	if idx := strings.LastIndex(procType, "/"); idx >= 0 {
		procType = procType[idx+1:]
	}
	title := strings.TrimSpace(e.Title)
	if title == "" {
		title = strings.TrimSpace(e.Ext.Description)
	}

	var traceIDs []string
	for _, l := range e.Links {
		if strings.HasSuffix(l.Rel, "/tracefile") && strings.TrimSpace(l.Href) != "" {
			if tid, err := NormalizeTraceID(l.Href); err == nil {
				traceIDs = append(traceIDs, tid)
			}
		}
	}

	return TraceRequestInfo{
		ID:                  id,
		URI:                 strings.TrimSpace(e.ID),
		Title:               title,
		Author:              author,
		User:                user,
		Client:              client,
		ObjectName:          strings.TrimSpace(e.Ext.Object.Name),
		ObjectType:          objType,
		ProcessType:         procType,
		Server:              srv,
		MaxExecutions:       e.Ext.Executions.Maximal,
		CompletedExecutions: e.Ext.Executions.Completed,
		Expires:             exp,
		Published:           strings.TrimSpace(e.Published),
		ParametersID:        strings.TrimSpace(e.Ext.ParametersID),
		Aggregated:          e.Ext.IsAggregated,
		TraceIDs:            traceIDs,
	}
}

func parseTraceRequestsFeed(data []byte) ([]TraceRequestInfo, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return []TraceRequestInfo{}, nil
	}
	var feed struct {
		XMLName xml.Name               `xml:"feed"`
		Entries []traceRequestEntryXML `xml:"entry"`
	}
	if err := xml.Unmarshal(data, &feed); err != nil {
		return nil, fmt.Errorf("parsing trace requests feed: %w", err)
	}
	out := make([]TraceRequestInfo, 0, len(feed.Entries))
	for _, entry := range feed.Entries {
		out = append(out, entry.toRequestInfo())
	}
	return out, nil
}

func selectCreatedTraceRequest(reqs []TraceRequestInfo, locationHeader, paramsID string) (TraceRequestInfo, error) {
	if loc := strings.TrimSpace(locationHeader); loc != "" {
		locID, err := NormalizeTraceRequestID(loc)
		if err != nil {
			return TraceRequestInfo{}, fmt.Errorf("invalid Location header %q on created trace request: %w", loc, err)
		}
		for _, r := range reqs {
			if r.ID == locID {
				return r, nil
			}
		}
		return TraceRequestInfo{}, fmt.Errorf("SAP returned Location %q (id %q), which was not present in the trace requests feed", loc, locID)
	}
	if pid := strings.TrimSpace(paramsID); pid != "" {
		var matches []TraceRequestInfo
		for _, r := range reqs {
			if r.ParametersID != "" && (r.ParametersID == pid || strings.HasSuffix(pid, "/"+r.ParametersID)) {
				matches = append(matches, r)
			}
		}
		if len(matches) == 1 {
			return matches[0], nil
		}
		if len(matches) > 1 {
			return TraceRequestInfo{}, fmt.Errorf("ambiguous trace request feed: %d entries matched parametersId %q and no Location header was returned", len(matches), pid)
		}
	}
	if len(reqs) == 1 {
		return reqs[0], nil
	}
	return TraceRequestInfo{}, fmt.Errorf("cannot identify created trace request among %d feed entries: response had no Location header and no unique parametersId match", len(reqs))
}
