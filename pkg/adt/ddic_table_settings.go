package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// TableSettings are the technical settings of a database table (SE13).
type TableSettings struct {
	XMLName      xml.Name       `json:"-" xml:"tableSettings"`
	Name         string         `json:"name" xml:"name,attr"`
	Version      string         `json:"version" xml:"version,attr"`
	DataClass    string         `json:"dataClass" xml:"dataClassCategory"`
	SizeCategory int            `json:"sizeCategory" xml:"sizeCategory"`
	Buffering    TableBuffering `json:"buffering" xml:"buffering"`
	StorageType  string         `json:"storageType,omitempty" xml:"storageType"`
	SharingType  string         `json:"sharingType,omitempty" xml:"sharingType"`
	LoadUnit     string         `json:"loadUnit,omitempty" xml:"loadUnit"`
	LoggingOn    bool           `json:"loggingEnabled" xml:"loggingEnabled"`
}

// TableBuffering holds SAP's own codes: allowed N (no), A (allowed but off), X (on);
// type P (single records), G (generic area), X (whole table).
type TableBuffering struct {
	Allowed       string `json:"allowed" xml:"allowed"`
	Type          string `json:"type" xml:"type"`
	AreaKeyFields int    `json:"areaKeyFields" xml:"areaKeyFields"`
}

// GetTableSettings reads the technical settings of a database table.
func (c *Client) GetTableSettings(ctx context.Context, table string) (*TableSettings, error) {
	if err := c.checkSafety(OpRead, "GetTableSettings"); err != nil {
		return nil, err
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/ddic/db/settings/"+url.PathEscape(strings.ToLower(table)), &RequestOptions{
		Method: http.MethodGet,
		Accept: "application/vnd.sap.adt.table.settings.v2+xml",
	})
	if err != nil {
		return nil, fmt.Errorf("reading the technical settings of %s: %w", table, err)
	}
	var s TableSettings
	if err := xml.Unmarshal(resp.Body, &s); err != nil {
		return nil, fmt.Errorf("parsing the technical settings of %s: %w", table, err)
	}
	return &s, nil
}
