package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// LockObject is a DDIC lock object (ENQU).
type LockObject struct {
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	Package         string          `json:"package"`
	Version         string          `json:"version"`
	AllowRFC        bool            `json:"allowRFC"`
	PrimaryTable    LockTable       `json:"primaryTable"`
	SecondaryTables []LockTable     `json:"secondaryTables"`
	LockParameters  []LockParameter `json:"lockParameters"`
	// LockModules are the generated ENQUEUE_/DEQUEUE_ function modules.
	LockModules []string `json:"lockModules"`
}

// LockTable is a table of a lock object and its lock mode (E, S, X, or empty for none).
type LockTable struct {
	TableName string `json:"tableName" xml:"tableName"`
	LockMode  string `json:"lockMode" xml:"lockMode"`
}

// LockParameter is one lock argument. Wanted is false when the function modules do not offer it.
type LockParameter struct {
	Name      string `json:"parameterName" xml:"parameterName"`
	TableName string `json:"tableName" xml:"tableName"`
	FieldName string `json:"fieldName" xml:"fieldName"`
	Wanted    bool   `json:"parameterWanted" xml:"parameterWanted"`
}

// GetLockObject reads a DDIC lock object.
func (c *Client) GetLockObject(ctx context.Context, name string) (*LockObject, error) {
	if err := c.checkSafety(OpRead, "GetLockObject"); err != nil {
		return nil, err
	}
	name = strings.ToUpper(name)
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/ddic/lockobjects/sources/"+url.PathEscape(name), &RequestOptions{
		Method: http.MethodGet,
		Accept: "application/vnd.sap.adt.lockobjects.v1+xml",
	})
	if err != nil {
		return nil, fmt.Errorf("reading lock object %s: %w", name, err)
	}
	return parseLockObject(resp.Body)
}

func parseLockObject(data []byte) (*LockObject, error) {
	var doc struct {
		XMLName     xml.Name `xml:"lockobject"`
		Name        string   `xml:"name,attr"`
		Description string   `xml:"description,attr"`
		Version     string   `xml:"version,attr"`
		Package     struct {
			Name string `xml:"name,attr"`
		} `xml:"packageRef"`
		Content struct {
			AllowRFC   bool            `xml:"allowRFC"`
			Primary    LockTable       `xml:"primaryTable"`
			Secondary  []LockTable     `xml:"secondaryTables>secondaryTable"`
			Parameters []LockParameter `xml:"lockParameters>lockParameter"`
			Modules    []struct {
				Name string `xml:"name,attr"`
			} `xml:"lockModules>lockModule"`
		} `xml:"content"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing lock object: %w", err)
	}
	obj := &LockObject{
		Name: doc.Name, Description: doc.Description, Package: doc.Package.Name, Version: doc.Version,
		AllowRFC: doc.Content.AllowRFC, PrimaryTable: doc.Content.Primary,
		SecondaryTables: append([]LockTable{}, doc.Content.Secondary...),
		LockParameters:  append([]LockParameter{}, doc.Content.Parameters...),
		LockModules:     []string{},
	}
	for _, m := range doc.Content.Modules {
		obj.LockModules = append(obj.LockModules, m.Name)
	}
	return obj, nil
}
