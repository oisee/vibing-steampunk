package adt

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// nameValidations are SAP's name checks by object type: the path and, where the
// service checks several types, the type it needs.
var nameValidations = map[string]struct{ path, adtType string }{
	"CLAS": {"oo/validation/objectname", "CLAS/OC"},
	"INTF": {"oo/validation/objectname", "INTF/OI"},
	"FUGR": {"functions/validation", "FUGR/F"},
	"DDLS": {"ddic/ddl/validation", ""},
	"DOMA": {"ddic/domains/validation", ""},
	"TABL": {"ddic/tables/validation", ""},
}

// NameCheck is SAP's verdict on the name of an object to create.
type NameCheck struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Package string `json:"package"`
	Valid   bool   `json:"valid"`
	// Message says why a name is refused, or what SAP warns about.
	Message string `json:"message,omitempty"`
}

// ValidateObjectName asks SAP whether an object of that type can be created with
// that name in that package. Nothing is created.
func (c *Client) ValidateObjectName(ctx context.Context, objectType, name, packageName string) (*NameCheck, error) {
	if err := c.checkSafety(OpRead, "ValidateObjectName"); err != nil {
		return nil, err
	}
	check := &NameCheck{Type: strings.ToUpper(objectType), Name: strings.ToUpper(name), Package: strings.ToUpper(packageName)}
	validation, known := nameValidations[check.Type]
	if !known {
		return nil, fmt.Errorf("no name check for object type %q: use CLAS, INTF, DDLS, DOMA, TABL or FUGR", objectType)
	}
	if check.Name == "" || check.Package == "" {
		return nil, fmt.Errorf("the name check needs an object name and a package")
	}
	query := url.Values{"objname": {check.Name}, "packagename": {check.Package}}
	accept := "application/vnd.sap.as+xml"
	if validation.adtType != "" {
		query.Set("objtype", validation.adtType)
	}
	if strings.HasPrefix(validation.path, "oo/") {
		accept += ";charset=UTF-8;dataname=com.sap.adt.oo.clifname.check"
	} else {
		query.Set("description", check.Name)
	}

	resp, err := c.transport.Request(ctx, "/sap/bc/adt/"+validation.path, &RequestOptions{
		Method: http.MethodPost,
		Query:  query,
		Accept: accept,
	})
	// Some of the services answer a refused name with 400 and an exception document.
	var refused *APIError
	if errors.As(err, &refused) && refused.StatusCode == http.StatusBadRequest {
		var exception struct {
			Type struct {
				ID string `xml:"id,attr"`
			} `xml:"type"`
			Message string `xml:"localizedMessage"`
		}
		if xml.Unmarshal([]byte(refused.Message), &exception) == nil &&
			(exception.Type.ID == "InvalidObjName" || exception.Type.ID == "InvalidClifName") {
			check.Message = exception.Message
			return check, nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("checking the name %s: %w", check.Name, err)
	}

	var verdict struct {
		CheckResult string `xml:"values>DATA>CHECK_RESULT"`
		Severity    string `xml:"values>DATA>SEVERITY"`
		ShortText   string `xml:"values>DATA>SHORT_TEXT"`
	}
	if err := xml.Unmarshal(resp.Body, &verdict); err != nil {
		return nil, fmt.Errorf("parsing the name check of %s: %w", check.Name, err)
	}
	switch {
	case verdict.Severity == "ERROR":
	case verdict.CheckResult == "X" || verdict.Severity == "OK":
		check.Valid = true
	default:
		return nil, fmt.Errorf("the name check of %s came back with an unknown verdict: CHECK_RESULT %q, SEVERITY %q, %s",
			check.Name, verdict.CheckResult, verdict.Severity, verdict.ShortText)
	}
	check.Message = verdict.ShortText
	return check, nil
}
