package adt

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// AuthorizationTraceFilter narrows the trace; empty fields match everything.
type AuthorizationTraceFilter struct {
	User         string
	Object       string // authorization object, e.g. S_TCODE
	OnlyFailures bool
	Limit        int // 100 when unset
}

// AuthorizationCheck is an entry of the user authorization trace (STUSERTRACE).
// SAP stores each check once per user and set of values, with the time of the first one.
type AuthorizationCheck struct {
	User        string            `json:"user"`
	Application string            `json:"application,omitempty"` // transaction, service, RFC function, ...
	Object      string            `json:"object"`
	Passed      bool              `json:"passed"`
	ReturnCode  int               `json:"rc"`
	Fields      map[string]string `json:"fields,omitempty"`
	Program     string            `json:"program,omitempty"`
	Line        int               `json:"line,omitempty"`
	FirstCall   time.Time         `json:"firstCall"` // UTC
}

// authorizationFields is the number of fields that an authorization object can have.
// The columns are numbered 1 to 9, then 0.
const authorizationFields = 10

// AuthorizationTrace reads the user authorization trace, newest entries first.
// SAP writes it only while the profile parameter auth/auth_user_trace is on.
func (c *Client) AuthorizationTrace(ctx context.Context, filter AuthorizationTraceFilter) ([]AuthorizationCheck, error) {
	values := make([]string, authorizationFields)
	for i := range values {
		values[i] = fmt.Sprintf("field%d", (i+1)%10)
	}
	var where []string
	if filter.User != "" {
		where = append(where, fmt.Sprintf("username = '%s'", sqlQuote(strings.ToUpper(filter.User))))
	}
	if filter.Object != "" {
		where = append(where, fmt.Sprintf("object = '%s'", sqlQuote(strings.ToUpper(filter.Object))))
	}
	if filter.OnlyFailures {
		where = append(where, "rc <> '0'")
	}
	query := "SELECT username, name, type, object, rc, " + strings.Join(values, ", ") + ", abapprog, abapline, firstcall FROM suauthvaltrc"
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	res, err := c.RunQuery(ctx, query+" ORDER BY firstcall DESCENDING", filter.Limit)
	if err != nil {
		return nil, fmt.Errorf("reading the authorization trace: %w", err)
	}

	names, err := c.authorizationFieldNames(ctx, res.Rows)
	if err != nil {
		return nil, err
	}
	checks := make([]AuthorizationCheck, 0, len(res.Rows))
	for _, row := range res.Rows {
		check := AuthorizationCheck{
			User:        cell(row, "USERNAME"),
			Application: cell(row, "NAME"),
			Object:      cell(row, "OBJECT"),
			Program:     cell(row, "ABAPPROG"),
			Fields:      map[string]string{},
		}
		if check.Application == "" {
			check.Application = cell(row, "TYPE")
		}
		check.ReturnCode, err = strconv.Atoi(cell(row, "RC"))
		if err != nil {
			return nil, fmt.Errorf("authorization trace: return code %q is not a number", cell(row, "RC"))
		}
		check.Passed = check.ReturnCode == 0
		check.Line, _ = strconv.Atoi(cell(row, "ABAPLINE"))
		if stamp := cell(row, "FIRSTCALL"); len(stamp) == 14 {
			check.FirstCall = parseSAPStamp(stamp[:8], stamp[8:])
		}
		for i, column := range values {
			value := cell(row, strings.ToUpper(column))
			if value == "" {
				continue
			}
			name := names[check.Object][i]
			if name == "" {
				name = strings.ToUpper(column)
			}
			check.Fields[name] = value
		}
		checks = append(checks, check)
	}
	return checks, nil
}

// authorizationFieldNames reads the field names of the authorization objects in rows from TOBJ.
func (c *Client) authorizationFieldNames(ctx context.Context, rows []map[string]interface{}) (map[string][authorizationFields]string, error) {
	names := map[string][authorizationFields]string{}
	var objects []string
	for _, row := range rows {
		object := cell(row, "OBJECT")
		if _, seen := names[object]; !seen {
			names[object] = [authorizationFields]string{}
			objects = append(objects, "'"+sqlQuote(object)+"'")
		}
	}
	if len(objects) == 0 {
		return names, nil
	}
	res, err := c.RunQuery(ctx, "SELECT objct, fiel1, fiel2, fiel3, fiel4, fiel5, fiel6, fiel7, fiel8, fiel9, fiel0 FROM tobj WHERE objct IN ( "+
		strings.Join(objects, ", ")+" )", len(objects))
	if err != nil {
		return nil, fmt.Errorf("reading the fields of the authorization objects: %w", err)
	}
	for _, row := range res.Rows {
		var fields [authorizationFields]string
		for i := range fields {
			fields[i] = cell(row, fmt.Sprintf("FIEL%d", (i+1)%10))
		}
		names[cell(row, "OBJCT")] = fields
	}
	return names, nil
}
