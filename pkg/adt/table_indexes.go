package adt

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// TableIndex is a secondary index of a database table.
type TableIndex struct {
	ID          string   `json:"id"`
	Description string   `json:"description,omitempty"`
	Unique      bool     `json:"unique"`
	Fields      []string `json:"fields"`
}

// GetTableIndexes reads the secondary indexes of a transparent table, each with
// its fields in index order. The primary key is not among them.
func (c *Client) GetTableIndexes(ctx context.Context, table string) ([]TableIndex, error) {
	if err := c.checkSafety(OpRead, "GetTableIndexes"); err != nil {
		return nil, err
	}
	table = strings.ToUpper(strings.TrimSpace(table))
	if table == "" {
		return nil, fmt.Errorf("table name is required")
	}
	// The listing of a table that does not exist is empty, like that of a table without an index.
	if _, err := c.transport.Request(ctx, "/sap/bc/adt/ddic/tables/"+url.PathEscape(strings.ToLower(table)), &RequestOptions{
		Method: http.MethodGet,
		Accept: "*/*",
	}); err != nil {
		return nil, fmt.Errorf("reading table %s: %w", table, err)
	}

	resp, err := c.transport.Request(ctx, "/sap/bc/adt/repository/nodestructure", &RequestOptions{
		Method: http.MethodPost,
		Query:  url.Values{"parent_type": {"TABL/DT"}, "parent_name": {table}, "withShortDescriptions": {"true"}},
		Accept: "*/*",
	})
	if err != nil {
		return nil, fmt.Errorf("listing the indexes of %s: %w", table, err)
	}
	var tree struct {
		Nodes []struct {
			Type        string `xml:"OBJECT_TYPE"`
			Name        string `xml:"OBJECT_NAME"`
			Description string `xml:"DESCRIPTION"`
		} `xml:"values>DATA>TREE_CONTENT>SEU_ADT_REPOSITORY_OBJ_NODE"`
	}
	if err := xml.Unmarshal(resp.Body, &tree); err != nil {
		return nil, fmt.Errorf("parsing the index list of %s: %w", table, err)
	}

	indexes := []TableIndex{}
	for _, node := range tree.Nodes {
		if node.Type != "TABL/DTI" || node.Name == "" {
			continue
		}
		index := TableIndex{ID: node.Name, Description: node.Description}
		if err := c.readTableIndex(ctx, table, &index); err != nil {
			return nil, err
		}
		indexes = append(indexes, index)
	}
	return indexes, nil
}

func (c *Client) readTableIndex(ctx context.Context, table string, index *TableIndex) error {
	name := table + "~" + index.ID
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/ddic/db/indexes/"+url.PathEscape(strings.ToLower(name))+"/source/main", &RequestOptions{
		Method: http.MethodGet,
		Accept: "application/json",
	})
	if err != nil {
		return fmt.Errorf("reading index %s: %w", name, err)
	}
	var source struct {
		Unique bool `json:"uniqueIndex"`
		Fields []struct {
			Name string `json:"fieldName"`
		} `json:"indexFields"`
	}
	if err := json.Unmarshal(resp.Body, &source); err != nil {
		return fmt.Errorf("parsing index %s: %w", name, err)
	}
	index.Unique = source.Unique
	index.Fields = make([]string, 0, len(source.Fields))
	for _, f := range source.Fields {
		index.Fields = append(index.Fields, f.Name)
	}
	return nil
}
