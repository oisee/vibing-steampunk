package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
)

// RenameResult is what a rename of the symbol at a position would touch.
type RenameResult struct {
	OldName string       `json:"oldName"`
	NewName string       `json:"newName"`
	Edits   []RenameEdit `json:"edits"`
}

// RenameEdit is one place in one source where the name has to be replaced.
type RenameEdit struct {
	URI   string `json:"uri"`
	Name  string `json:"name,omitempty"` // the object the source belongs to
	Type  string `json:"type,omitempty"`
	Range string `json:"range"` // #start=line,column;end=line,column (line from 1, column from 0)
}

// RenameSymbol asks SAP which places a rename of the symbol at line, column
// has to change, in every object that uses it. It only evaluates: nothing is
// locked or written.
func (c *Client) RenameSymbol(ctx context.Context, sourceURL string, line, column int, newName string) (*RenameResult, error) {
	if err := c.checkSafety(OpIntelligence, "RenameSymbol"); err != nil {
		return nil, err
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/refactorings", &RequestOptions{
		Method: http.MethodPost,
		Query: url.Values{
			"step": {"evaluate"},
			"rel":  {"http://www.sap.com/adt/relations/refactoring/rename"},
			"uri":  {fmt.Sprintf("%s#start=%d,%d;end=%d,%d", sourceURL, line, column, line, column)},
		},
		ContentType: "application/*",
		Accept:      "application/*",
	})
	if err != nil {
		return nil, fmt.Errorf("evaluating rename: %w", err)
	}
	var answer struct {
		OldName string `xml:"oldName"`
		Objects []struct {
			URI    string `xml:"uri,attr"`
			Name   string `xml:"name,attr"`
			Type   string `xml:"type,attr"`
			Deltas []struct {
				Range string `xml:"rangeFragment"`
			} `xml:"textReplaceDeltas>textReplaceDelta"`
		} `xml:"genericRefactoring>affectedObjects>affectedObject"`
	}
	if err := xml.Unmarshal(resp.Body, &answer); err != nil {
		return nil, fmt.Errorf("parsing rename: %w", err)
	}
	result := &RenameResult{OldName: answer.OldName, NewName: newName, Edits: []RenameEdit{}}
	for _, o := range answer.Objects {
		for _, d := range o.Deltas {
			result.Edits = append(result.Edits, RenameEdit{URI: o.URI, Name: o.Name, Type: o.Type, Range: d.Range})
		}
	}
	return result, nil
}
