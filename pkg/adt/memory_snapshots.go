package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// MemorySnapshot describes a debugger snapshot listed by Memory Inspector.
type MemorySnapshot struct {
	ID              string `xml:"id" json:"id"`
	User            string `xml:"user" json:"user"`
	OriginalUser    string `xml:"originalUser" json:"originalUser"`
	Timestamp       string `xml:"timestamp" json:"timestamp"`
	ProgramName     string `xml:"programName" json:"programName"`
	TransactionCode string `xml:"transactionCode" json:"transactionCode,omitempty"`
	Size            int64  `xml:"size" json:"size"`
	ZipSize         int64  `xml:"zipSize" json:"zipSize"`
	ErrorCode       string `xml:"errorCode" json:"errorCode,omitempty"`
	ErrorText       string `xml:"errorText" json:"errorText,omitempty"`
}

// ListMemorySnapshots returns visible snapshots matching the optional user filters.
func (c *Client) ListMemorySnapshots(ctx context.Context, user, originalUser string) ([]MemorySnapshot, error) {
	if err := c.checkSafety(OpRead, "ListMemorySnapshots"); err != nil {
		return nil, err
	}
	query := url.Values{}
	if user != "" {
		query.Set("user", strings.ToUpper(user))
	}
	if originalUser != "" {
		query.Set("originalUser", strings.ToUpper(originalUser))
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/runtime/memory/snapshots", &RequestOptions{
		Method: http.MethodGet, Query: query, Accept: "application/vnd.sap.adt.runtime.memory.snapshots.v1+xml",
	})
	if err != nil {
		return nil, fmt.Errorf("listing memory snapshots: %w", err)
	}
	var list struct {
		XMLName xml.Name         `xml:"snapshotsList"`
		Items   []MemorySnapshot `xml:"snapshots>snapshot"`
		Code    string           `xml:"jobErrorCode"`
		Text    string           `xml:"jobErrorText"`
	}
	list.Items = []MemorySnapshot{}
	if err := xml.Unmarshal(resp.Body, &list); err != nil {
		return nil, fmt.Errorf("decoding memory snapshots: %w", err)
	}
	if list.Code != "" || list.Text != "" {
		return nil, fmt.Errorf("memory snapshot job %s: %s", list.Code, list.Text)
	}
	return list.Items, nil
}
