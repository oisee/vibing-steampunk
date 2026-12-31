package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// CDSCreateStatement is the SQL SAP generates for one object of a DDL source.
type CDSCreateStatement struct {
	Name string `json:"name"`
	SQL  string `json:"sql"`
}

// CDSCreateStatements returns the database CREATE statements of a CDS entity:
// "Show SQL CREATE Statement" in Eclipse ADT. SAP only accepts it as a POST;
// nothing is created.
func (c *Client) CDSCreateStatements(ctx context.Context, name string) ([]CDSCreateStatement, error) {
	if err := c.checkSafety(OpRead, "CDSCreateStatements"); err != nil {
		return nil, err
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/ddic/ddl/createstatements/"+url.PathEscape(strings.ToUpper(name)), &RequestOptions{
		Method: http.MethodPost,
		Accept: "application/vnd.sap.adt.ddl.createStatements+xml",
	})
	if err != nil {
		return nil, fmt.Errorf("reading the SQL of %s: %w", name, err)
	}
	var answer struct {
		Statements []struct {
			Name string `xml:"name,attr"`
			SQL  string `xml:"statement"`
		} `xml:"createStatements>createStatement"`
	}
	if err := xml.Unmarshal(resp.Body, &answer); err != nil {
		return nil, fmt.Errorf("parsing the SQL of %s: %w", name, err)
	}
	statements := make([]CDSCreateStatement, 0, len(answer.Statements))
	for _, s := range answer.Statements {
		statements = append(statements, CDSCreateStatement{Name: s.Name, SQL: strings.TrimSpace(s.SQL)})
	}
	return statements, nil
}
