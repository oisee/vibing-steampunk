package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// CrossTrace identifies a captured request and its record count.
type CrossTrace struct {
	TraceID         string `xml:"traceId" json:"traceId"`
	RequestType     string `xml:"requestType" json:"requestType"`
	RequestName     string `xml:"requestName" json:"requestName"`
	NumberOfRecords int64  `xml:"numberOfRecords" json:"numberOfRecords"`
}

// ListCrossTraces lists captured requests, optionally filtered by trace user.
func (c *Client) ListCrossTraces(ctx context.Context, user string) ([]CrossTrace, error) {
	if err := c.checkSafety(OpRead, "ListCrossTraces"); err != nil {
		return nil, err
	}
	q := url.Values{}
	if user != "" {
		q.Set("traceUser", strings.ToUpper(user))
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/crosstrace/traces", &RequestOptions{
		Method: http.MethodGet, Accept: "application/xml", Query: q,
	})
	if err != nil {
		return nil, fmt.Errorf("listing cross traces: %w", err)
	}
	var list struct {
		XMLName xml.Name     `xml:"traces"`
		Traces  []CrossTrace `xml:"trace"`
	}
	list.Traces = []CrossTrace{}
	if err := xml.Unmarshal(resp.Body, &list); err != nil {
		return nil, fmt.Errorf("decoding cross traces: %w", err)
	}
	return list.Traces, nil
}
