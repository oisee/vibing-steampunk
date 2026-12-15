package adt

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"strings"
)

// --- Transport Types ---

// TransportRequest represents a transport request (workbench or customizing)
type TransportRequest struct {
	Number      string `json:"number"`
	Owner       string `json:"owner"`
	Description string `json:"description"`
	Status      string `json:"status"`
	Target      string `json:"target,omitempty"`
	Type        string `json:"type"` // workbench or customizing
	// Bucket is "modifiable" or "released": the organizer's own grouping,
	// which is what tells a D from an R at a glance.
	Bucket string `json:"bucket,omitempty"`
	// Project and ProjectID name the CTS project the organizer filed the
	// request under, when the tree carries that level.
	Project   string          `json:"project,omitempty"`
	ProjectID string          `json:"projectId,omitempty"`
	Tasks     []TransportTask `json:"tasks,omitempty"`
}

// TransportTask represents a task within a transport request
type TransportTask struct {
	Number      string            `json:"number"`
	Owner       string            `json:"owner"`
	Description string            `json:"description"`
	Status      string            `json:"status"`
	Objects     []TransportObject `json:"objects,omitempty"`
}

// TransportObject represents an object in a transport task
type TransportObject struct {
	PGMID   string `json:"pgmid"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	ObjInfo string `json:"objInfo,omitempty"`
}

// UserTransports represents transport requests for a user
type UserTransports struct {
	Workbench   []TransportRequest `json:"workbench"`
	Customizing []TransportRequest `json:"customizing"`
}

// TransportInfo represents information about an object's transport status
type TransportInfo struct {
	PGMID        string             `json:"pgmid"`
	Object       string             `json:"object"`
	ObjectName   string             `json:"objectName"`
	Operation    string             `json:"operation"`
	DevClass     string             `json:"devClass"`
	Recording    string             `json:"recording"`
	Transports   []TransportRequest `json:"transports,omitempty"`
	LockedByUser string             `json:"lockedByUser,omitempty"`
	LockedInTask string             `json:"lockedInTask,omitempty"`
}

const (
	acceptTransportOrganizerV1     = "application/vnd.sap.adt.transportorganizer.v1+xml"
	acceptTransportOrganizerTreeV1 = "application/vnd.sap.adt.transportorganizertree.v1+xml"
)

// --- Transport Operations ---

// GetUserTransports retrieves all transport requests for a user: workbench
// and customizing, modifiable and released, grouped by target system.
//
// It is QueryTransports with the defaults (see TransportQuery); callers that
// need a different filter, a date window or a specific source use
// QueryUserTransports directly.
func (c *Client) GetUserTransports(ctx context.Context, userName string) (*UserTransports, error) {
	res, err := c.QueryUserTransports(ctx, TransportQuery{User: userName, Targets: true})
	if err != nil {
		return nil, err
	}
	return res.Transports, nil
}

// userTransportsViaSQL groups the E070/E07T fallback rows the way the ADT tree
// would have. A failing query is already swallowed inside listTransportsViaSQL;
// what comes back as an error here is a caller mistake — no user name at all,
// or one that is not a user name — and that is worth saying out loud rather
// than answering with an empty list a second time.
func (c *Client) userTransportsViaSQL(ctx context.Context, user string) (*UserTransports, error) {
	rows, err := c.listTransportsViaSQL(ctx, user)
	if err != nil {
		return nil, err
	}

	result := &UserTransports{}
	for _, row := range rows {
		tr := TransportRequest{
			Number:      row.Number,
			Owner:       row.Owner,
			Description: row.Description,
			Status:      row.Status,
			Target:      row.Target,
		}
		if row.Type == "W" {
			tr.Type = "customizing"
			result.Customizing = append(result.Customizing, tr)
		} else {
			tr.Type = "workbench"
			result.Workbench = append(result.Workbench, tr)
		}
	}

	return result, nil
}

func parseUserTransports(data []byte) (*UserTransports, error) {
	requests, err := parseCTSRequests(data)
	if err != nil {
		return nil, err
	}

	result := &UserTransports{}
	for _, r := range requests {
		r.fillFromStructure()

		tr := TransportRequest{
			Number:      r.Number,
			Owner:       r.Owner,
			Description: r.Desc,
			Status:      r.Status,
			Target:      r.Target,
			Bucket:      r.Bucket,
			Project:     r.Project,
			ProjectID:   r.ProjectID,
		}
		if tr.Bucket == "" {
			tr.Bucket = bucketForStatus(tr.Status)
		}
		for _, t := range r.Tasks {
			task := TransportTask{
				Number:      t.Number,
				Owner:       t.Owner,
				Description: t.Desc,
				Status:      t.Status,
			}
			for _, o := range t.Objects {
				task.Objects = append(task.Objects, TransportObject{
					PGMID:   o.PgmID,
					Type:    o.Type,
					Name:    o.Name,
					ObjInfo: o.Info,
				})
			}
			tr.Tasks = append(tr.Tasks, task)
		}

		// A document that separates workbench from customizing says so
		// structurally; one that does not carries it in tm:type (K/W).
		if r.Section == "customizing" || (r.Section == "" && r.Type == "W") {
			tr.Type = "customizing"
			result.Customizing = append(result.Customizing, tr)
		} else {
			tr.Type = "workbench"
			result.Workbench = append(result.Workbench, tr)
		}
	}

	return result, nil
}

// GetTransportInfo retrieves transport information for an object.
// Returns available transports and whether the object is locked.
func (c *Client) GetTransportInfo(ctx context.Context, objectURL string, devClass string) (*TransportInfo, error) {
	// Safety check
	if err := c.checkSafety(OpTransport, "GetTransportInfo"); err != nil {
		return nil, err
	}

	body := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<asx:abap xmlns:asx="http://www.sap.com/abapxml" version="1.0">
  <asx:values>
    <DATA>
      <DEVCLASS>%s</DEVCLASS>
      <OPERATION>I</OPERATION>
      <URI>%s</URI>
    </DATA>
  </asx:values>
</asx:abap>`, escapeXML(devClass), escapeXML(objectURL))

	resp, err := c.transport.Request(ctx, "/sap/bc/adt/cts/transportchecks", &RequestOptions{
		Method:      http.MethodPost,
		Body:        []byte(body),
		ContentType: "application/vnd.sap.as+xml; charset=UTF-8; dataname=com.sap.adt.transport.service.checkData",
		Accept:      "application/vnd.sap.as+xml;charset=UTF-8;dataname=com.sap.adt.transport.service.checkData",
	})
	if err != nil {
		return nil, fmt.Errorf("get transport info failed: %w", err)
	}

	return parseTransportInfo(resp.Body)
}

func parseTransportInfo(data []byte) (*TransportInfo, error) {
	// Basic parsing - extract main fields
	type dataType struct {
		PGMID      string `xml:"PGMID"`
		Object     string `xml:"OBJECT"`
		ObjectName string `xml:"OBJECTNAME"`
		Operation  string `xml:"OPERATION"`
		DevClass   string `xml:"DEVCLASS"`
		Recording  string `xml:"RECORDING"`
	}
	type values struct {
		Data dataType `xml:"DATA"`
	}
	type abap struct {
		Values values `xml:"values"`
	}

	// Strip namespace prefix
	xmlStr := strings.ReplaceAll(string(data), "asx:", "")

	var resp abap
	if err := xml.Unmarshal([]byte(xmlStr), &resp); err != nil {
		return nil, fmt.Errorf("parsing transport info: %w", err)
	}

	return &TransportInfo{
		PGMID:      resp.Values.Data.PGMID,
		Object:     resp.Values.Data.Object,
		ObjectName: resp.Values.Data.ObjectName,
		Operation:  resp.Values.Data.Operation,
		DevClass:   resp.Values.Data.DevClass,
		Recording:  resp.Values.Data.Recording,
	}, nil
}

// CreateTransport creates a new transport request.
// Returns the transport number on success.
func (c *Client) CreateTransport(ctx context.Context, objectURL string, description string, devClass string) (string, error) {
	// Safety check
	if err := c.checkSafety(OpTransport, "CreateTransport"); err != nil {
		return "", err
	}

	body := c.newRequestBody("K", description, "", "", true)

	resp, err := c.transport.Request(ctx, "/sap/bc/adt/cts/transportrequests", &RequestOptions{
		Method:      http.MethodPost,
		Body:        []byte(body),
		ContentType: acceptTransportOrganizerV1,
		Accept:      acceptTransportOrganizerV1,
	})
	if err != nil {
		return "", fmt.Errorf("create transport failed: %w", err)
	}

	return parseCreateTransportResponse(resp.Body)
}

// ReleaseTransport releases a transport request.
// Returns release reports/messages.
func (c *Client) ReleaseTransport(ctx context.Context, transportNumber string, ignoreLocks bool) ([]string, error) {
	// Safety check
	if err := c.checkSafety(OpTransport, "ReleaseTransport"); err != nil {
		return nil, err
	}

	transportNumber = strings.ToUpper(transportNumber)

	// Validate transport number format (e.g., DEVK900001)
	if len(transportNumber) != 10 {
		return nil, fmt.Errorf("invalid transport number format: %s (expected 10 characters)", transportNumber)
	}

	action := "newreleasejobs"
	if ignoreLocks {
		action = "relwithignlock"
	}

	endpoint := fmt.Sprintf("/sap/bc/adt/cts/transportrequests/%s/%s", transportNumber, action)
	resp, err := c.transport.Request(ctx, endpoint, &RequestOptions{
		Method: http.MethodPost,
		Accept: "application/*",
	})
	if err != nil {
		return nil, fmt.Errorf("release transport failed: %w", err)
	}

	return parseReleaseResult(resp.Body)
}

// releaseReport is one chkrun:checkReport of a release answer.
type releaseReport struct {
	Reporter   string `xml:"reporter,attr"`
	Status     string `xml:"status,attr"`
	StatusText string `xml:"statusText,attr"`
	Messages   []struct {
		Type string `xml:"type,attr"`
		Text string `xml:"shortText,attr"`
	} `xml:"checkMessageList>checkMessage"`
}

// parseReleaseReports reads the check reports of a release answer. An empty
// answer has none; one that is there but cannot be read is an error, not
// "no reports" -- that would read as a release that went through.
func parseReleaseReports(data []byte) ([]releaseReport, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	xmlStr := string(data)
	xmlStr = strings.ReplaceAll(xmlStr, "tm:", "")
	xmlStr = strings.ReplaceAll(xmlStr, "chkrun:", "")

	type root struct {
		Reports []releaseReport `xml:"releasereports>checkReport"`
	}
	var resp root
	if err := xml.Unmarshal([]byte(xmlStr), &resp); err != nil {
		return nil, fmt.Errorf("the release answer cannot be read (%v), so whether the request was released is unknown; check it in the transport organizer", err)
	}
	return resp.Reports, nil
}

func parseReleaseResult(data []byte) ([]string, error) {
	reports, err := parseReleaseReports(data)
	if err != nil {
		return nil, err
	}
	var messages []string
	for _, r := range reports {
		messages = append(messages, fmt.Sprintf("[%s] Status: %s", r.Reporter, r.Status))
		for _, m := range r.Messages {
			messages = append(messages, fmt.Sprintf("  [%s] %s", m.Type, m.Text))
		}
	}

	return messages, nil
}

// --- New Transport Management Types and Methods ---

// TransportSummary represents a transport request summary for list operations
type TransportSummary struct {
	Number      string `json:"number"`
	Owner       string `json:"owner"`
	Description string `json:"description"`
	Type        string `json:"type"`   // K=Workbench, W=Customizing, S=Task
	Status      string `json:"status"` // D=Modifiable, R=Released
	StatusText  string `json:"statusText"`
	Target      string `json:"target"`
	TargetDesc  string `json:"targetDesc"`
	ChangedAt   string `json:"changedAt"`
	Client      string `json:"client"`
	Bucket      string `json:"bucket,omitempty"`  // modifiable or released
	Project     string `json:"project,omitempty"` // CTS project, when grouped
}

// TransportDetails represents detailed transport information
type TransportDetails struct {
	TransportSummary
	Tasks   []TransportTaskV2   `json:"tasks,omitempty"`
	Objects []TransportObjectV2 `json:"objects,omitempty"`
	// RequestObjects are the entries the request holds itself, outside its
	// tasks, when the answer lists them apart (Objects aggregates them).
	RequestObjects []TransportObjectV2 `json:"requestObjects,omitempty"`
}

// TransportTaskV2 represents a task within a transport request (extended version)
type TransportTaskV2 struct {
	Number      string              `json:"number"`
	Parent      string              `json:"parent"`
	Owner       string              `json:"owner"`
	Description string              `json:"description"`
	Type        string              `json:"type"`
	Status      string              `json:"status"`
	StatusText  string              `json:"statusText"`
	Objects     []TransportObjectV2 `json:"objects,omitempty"`
}

// TransportObjectV2 represents an object in a transport (extended version)
type TransportObjectV2 struct {
	PgmID    string `json:"pgmid"` // R3TR, LIMU, CORR
	Type     string `json:"type"`  // PROG, CLAS, DEVC, etc.
	Name     string `json:"name"`
	WBType   string `json:"wbtype"` // PROG/P, CLAS/OC, etc.
	Info     string `json:"info"`   // "Program", "Class", etc.
	Position int    `json:"position"`
}

// CreateTransportOptions for creating transport requests
type CreateTransportOptions struct {
	Description    string
	Package        string
	TransportLayer string
	Type           string // "workbench" or "customizing"
	CTSProject     string // CTS project; empty uses the configured one (WithCTSProject)
	Target         string // transport target; empty uses the configured one (WithTransportTarget)
}

// ReleaseTransportOptions for releasing transports
type ReleaseTransportOptions struct {
	IgnoreLocks bool
	SkipATC     bool
}

// ListTransports lists transport requests for a user as flat rows: workbench
// and customizing, modifiable and released (the defaults of TransportQuery).
//
// It is QueryTransports with the defaults; callers that need a different
// filter, a date window or a specific source use QueryTransports directly.
func (c *Client) ListTransports(ctx context.Context, user string) ([]TransportSummary, error) {
	res, err := c.QueryTransports(ctx, TransportQuery{User: user, Targets: true})
	if err != nil {
		return nil, err
	}
	return FlattenTransports(res.Transports), nil
}

// as4userPredicate builds the E070~AS4USER condition for the fallback query,
// or "" when every user is wanted.
//
// Eclipse ADT spells "all users" as '*', and so does this tool's own parameter
// documentation. It reached the query as a literal, and AS4USER = '*' matches
// no row, so a wildcard listing looked like an empty system (#140). A '*' now
// drops the predicate entirely, and a '*' inside a name becomes a LIKE prefix
// the way ADT treats it.
//
// The name is interpolated into SQL, so it is also the one place a caller's
// string reaches the database: anything that is not a plausible SAP user name
// is refused rather than quoted, since a name that could close the literal has
// no legitimate reading.
func as4userPredicate(user string) (string, error) {
	name := strings.ToUpper(strings.TrimSpace(user))

	if name == "" {
		return "", fmt.Errorf("no user to list transports for: pass a user name, " +
			"or '*' for every user (the connection does not carry one — a browser " +
			"SSO session has no configured user name)")
	}

	if name == "*" {
		return "", nil
	}

	for _, r := range name {
		switch {
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '_', r == '-', r == '.', r == '/', r == '*':
		default:
			return "", fmt.Errorf("invalid SAP user name %q: expected letters, digits, "+
				"and _ - . / or '*' for every user", user)
		}
	}

	if strings.Contains(name, "*") {
		return "e070~AS4USER LIKE '" + strings.ReplaceAll(name, "*", "%") + "'", nil
	}

	return "e070~AS4USER = '" + name + "'", nil
}

// listTransportsViaSQL queries E070/E07T for the user's modifiable workbench
// and customizing requests. Used as the last fallback when the organizer tree
// answers nothing (common on sandbox systems without transport routes).
func (c *Client) listTransportsViaSQL(ctx context.Context, user string) ([]TransportSummary, error) {
	return c.listTransportsViaSQLQuery(ctx, user, "KW", "D")
}

// listTransportsViaSQLQuery is listTransportsViaSQL with the request types
// (letters of K, W, T) and statuses (letters of D, R) spelled out. Request
// texts come in the session language, the way the organizer tree delivers
// them, instead of English only.
func (c *Client) listTransportsViaSQLQuery(ctx context.Context, user, types, statuses string) ([]TransportSummary, error) {
	// '*' is the wildcard Eclipse ADT uses for "every user". It was being
	// compared literally (AS4USER = '*'), which no row matches, so the wildcard
	// answered "no transports found" instead of everyone's (#140).
	predicate, err := as4userPredicate(user)
	if err != nil {
		return nil, err
	}

	// TRFUNCTION: K=Workbench request, W=Customizing request, T=Transport of copies, S=Task
	// TRSTATUS: D=Modifiable, L=Modifiable (protected), R=Released, N=Released (import started)
	conditions := []string{
		"e070~TRSTATUS IN (" + sqlLetterList(statuses, map[string]string{"D": "'D', 'L'", "R": "'R', 'N'"}) + ")",
		"e070~TRFUNCTION IN (" + sqlLetterList(types, nil) + ")",
	}
	if predicate != "" {
		conditions = append([]string{predicate}, conditions...)
	}

	query := `SELECT e070~TRKORR, e070~TRFUNCTION, e070~TRSTATUS, e070~TARSYSTEM,
		e070~AS4USER, e070~AS4DATE, e070~AS4TIME, e07t~AS4TEXT
		FROM E070 AS e070
		LEFT OUTER JOIN E07T AS e07t ON e070~TRKORR = e07t~TRKORR AND e07t~LANGU = '` + sapLanguageKey(c.config.Language) + `'
		WHERE ` + strings.Join(conditions, "\n\t\tAND ") + `
		ORDER BY e070~TRKORR DESCENDING`

	result, err := c.RunQuery(ctx, query, 100)
	if err != nil {
		// If SQL query fails, return empty list (not an error)
		return []TransportSummary{}, nil
	}

	var transports []TransportSummary
	for _, row := range result.Rows {
		tr := TransportSummary{
			Number:      getString(row, "TRKORR"),
			Owner:       getString(row, "AS4USER"),
			Description: getString(row, "AS4TEXT"),
			Type:        getString(row, "TRFUNCTION"),
			Status:      getString(row, "TRSTATUS"),
			Target:      getString(row, "TARSYSTEM"),
		}

		tr.StatusText = transportStatusText(tr.Status)
		tr.Bucket = bucketForStatus(tr.Status)

		// Map type code to text
		switch tr.Type {
		case "K":
			tr.Type = "K"
			tr.TargetDesc = "Workbench Request"
		case "W":
			tr.Type = "W"
			tr.TargetDesc = "Customizing Request"
		case "T":
			tr.Type = "T"
			tr.TargetDesc = "Transport of Copies"
		}

		// Format date/time if available
		date := getString(row, "AS4DATE")
		time := getString(row, "AS4TIME")
		if date != "" && time != "" {
			tr.ChangedAt = date + time
		}

		transports = append(transports, tr)
	}

	return transports, nil
}

// getString safely extracts a string value from a row map
func getString(row map[string]interface{}, key string) string {
	if v, ok := row[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// sqlLetterList turns letters such as "KW" into a quoted SQL list, expanding a
// letter through expand when one status letter stands for several codes.
func sqlLetterList(letters string, expand map[string]string) string {
	var parts []string
	for _, r := range letters {
		l := string(r)
		if e, ok := expand[l]; ok {
			parts = append(parts, e)
			continue
		}
		parts = append(parts, "'"+l+"'")
	}
	if len(parts) == 0 {
		return "''"
	}
	return strings.Join(parts, ", ")
}

// parseTransportList extracts the transport summaries from a CTS listing.
//
// Requests the server placed in a released bucket are skipped: ListTransports
// is documented to return modifiable requests, and the E070 fallback below
// filters TRSTATUS = 'D'. A flat document, which carries no bucket, is
// returned whole.
func parseTransportList(data []byte) ([]TransportSummary, error) {
	requests, err := parseCTSRequests(data)
	if err != nil {
		return nil, err
	}

	var transports []TransportSummary
	for _, r := range requests {
		if r.isReleased() {
			continue
		}
		r.fillFromStructure()

		transports = append(transports, TransportSummary{
			Number:      r.Number,
			Owner:       r.Owner,
			Description: r.Desc,
			Type:        r.Type,
			Status:      r.Status,
			StatusText:  r.StatusText,
			Target:      r.Target,
			TargetDesc:  r.TargetDesc,
			ChangedAt:   r.LastChanged,
			Client:      r.Client,
		})
	}

	return transports, nil
}

// GetTransport returns detailed transport information
func (c *Client) GetTransport(ctx context.Context, number string) (*TransportDetails, error) {
	// Safety check
	if err := c.config.Safety.CheckTransport(number, "GetTransport", false); err != nil {
		return nil, err
	}

	if number == "" {
		return nil, fmt.Errorf("transport number is required")
	}

	path := fmt.Sprintf("/sap/bc/adt/cts/transportrequests/%s", strings.ToUpper(number))

	resp, err := c.transport.Request(ctx, path, &RequestOptions{
		Method: http.MethodGet,
		Accept: acceptTransportOrganizerV1,
	})
	if err != nil {
		return nil, fmt.Errorf("getting transport %s: %w", number, err)
	}

	return parseTransportDetail(resp.Body)
}

func parseTransportDetail(data []byte) (*TransportDetails, error) {
	// Strip namespace prefixes
	xmlStr := string(data)
	xmlStr = strings.ReplaceAll(xmlStr, "tm:", "")

	type abapObject struct {
		PgmID    string `xml:"pgmid,attr"`
		Type     string `xml:"type,attr"`
		Name     string `xml:"name,attr"`
		WBType   string `xml:"wbtype,attr"`
		ObjInfo  string `xml:"obj_info,attr"`
		Position string `xml:"position,attr"`
	}
	type task struct {
		Number      string       `xml:"number,attr"`
		Parent      string       `xml:"parent,attr"`
		Owner       string       `xml:"owner,attr"`
		Desc        string       `xml:"desc,attr"`
		Type        string       `xml:"type,attr"`
		Status      string       `xml:"status,attr"`
		StatusText  string       `xml:"status_text,attr"`
		LastChanged string       `xml:"lastchanged_timestamp,attr"`
		Objects     []abapObject `xml:"abap_object"`
	}
	type request struct {
		Number      string       `xml:"number,attr"`
		Owner       string       `xml:"owner,attr"`
		Desc        string       `xml:"desc,attr"`
		Type        string       `xml:"type,attr"`
		Status      string       `xml:"status,attr"`
		StatusText  string       `xml:"status_text,attr"`
		Target      string       `xml:"target,attr"`
		TargetDesc  string       `xml:"target_desc,attr"`
		Client      string       `xml:"source_client,attr"`
		LastChanged string       `xml:"lastchanged_timestamp,attr"`
		Objects     []abapObject `xml:"abap_object"`
		AllObjects  struct {
			Objects []abapObject `xml:"abap_object"`
		} `xml:"all_objects"`
		Tasks []task `xml:"task"`
	}
	type root struct {
		Request *request `xml:"request"`
	}

	var resp root
	if err := xml.Unmarshal([]byte(xmlStr), &resp); err != nil {
		return nil, fmt.Errorf("parsing transport: %w", err)
	}

	if resp.Request == nil {
		return nil, fmt.Errorf("transport not found in response")
	}

	req := resp.Request
	t := &TransportDetails{
		TransportSummary: TransportSummary{
			Number:      req.Number,
			Owner:       req.Owner,
			Description: req.Desc,
			Type:        req.Type,
			Status:      req.Status,
			StatusText:  req.StatusText,
			Target:      req.Target,
			TargetDesc:  req.TargetDesc,
			ChangedAt:   req.LastChanged,
			Client:      req.Client,
		},
	}

	// Convert objects
	objects := req.Objects
	if len(req.AllObjects.Objects) > 0 {
		objects = req.AllObjects.Objects
	}
	for _, obj := range objects {
		pos := 0
		if obj.Position != "" {
			fmt.Sscanf(obj.Position, "%d", &pos)
		}
		t.Objects = append(t.Objects, TransportObjectV2{
			PgmID:    obj.PgmID,
			Type:     obj.Type,
			Name:     obj.Name,
			WBType:   obj.WBType,
			Info:     obj.ObjInfo,
			Position: pos,
		})
	}

	if len(req.AllObjects.Objects) > 0 {
		for _, obj := range req.Objects {
			t.RequestObjects = append(t.RequestObjects, TransportObjectV2{
				PgmID: obj.PgmID, Type: obj.Type, Name: obj.Name, WBType: obj.WBType, Info: obj.ObjInfo,
			})
		}
	}

	// Convert tasks
	for _, task := range req.Tasks {
		tt := TransportTaskV2{
			Number:      task.Number,
			Parent:      task.Parent,
			Owner:       task.Owner,
			Description: task.Desc,
			Type:        task.Type,
			Status:      task.Status,
			StatusText:  task.StatusText,
		}
		for _, obj := range task.Objects {
			pos := 0
			if obj.Position != "" {
				fmt.Sscanf(obj.Position, "%d", &pos)
			}
			tt.Objects = append(tt.Objects, TransportObjectV2{
				PgmID:    obj.PgmID,
				Type:     obj.Type,
				Name:     obj.Name,
				WBType:   obj.WBType,
				Info:     obj.ObjInfo,
				Position: pos,
			})
		}
		t.Tasks = append(t.Tasks, tt)
	}

	return t, nil
}

// CreateTransportV2 creates a new transport request with options
func (c *Client) CreateTransportV2(ctx context.Context, opts CreateTransportOptions) (string, error) {
	// Safety check
	if err := c.config.Safety.CheckTransport("", "CreateTransport", true); err != nil {
		return "", err
	}

	if opts.Description == "" {
		return "", fmt.Errorf("description is required")
	}
	if opts.Package == "" {
		return "", fmt.Errorf("package is required")
	}

	// Default to workbench request
	reqType := "K"
	if strings.ToLower(opts.Type) == "customizing" {
		reqType = "W"
	}

	body := c.newRequestBody(reqType, opts.Description, opts.Target, opts.CTSProject, true)

	query := make(map[string][]string)
	if opts.TransportLayer != "" {
		query["transportLayer"] = []string{opts.TransportLayer}
	}

	resp, err := c.transport.Request(ctx, "/sap/bc/adt/cts/transportrequests", &RequestOptions{
		Method:      http.MethodPost,
		Query:       query,
		Body:        []byte(body),
		ContentType: acceptTransportOrganizerV1,
		Accept:      acceptTransportOrganizerV1,
	})
	if err != nil {
		return "", fmt.Errorf("creating transport: %w", err)
	}

	return parseCreateTransportResponse(resp.Body)
}

// newRequestBody is the body ADT's transportrequests endpoint takes to create a
// request, with one task for the logged-on user when withTask is set (a
// transport of copies has none). An empty target or project falls back to the
// configured one, and to SAP's own default after that.
//
// ADT's answer names the project by its external ID, not by the name it stored
// in E070A (SAP_CTS_PROJECT), which is the record.
func (c *Client) newRequestBody(reqType, description, target, project string, withTask bool) string {
	if target == "" {
		target = c.config.TransportTarget
	}
	if project == "" {
		project = c.config.CTSProject
	}
	task := ""
	if withTask {
		task = fmt.Sprintf("\n    <tm:task tm:owner=\"%s\"/>", escapeXML(strings.ToUpper(c.config.Username)))
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<tm:root xmlns:tm="http://www.sap.com/cts/adt/tm" tm:useraction="newrequest">
  <tm:request tm:type="%s" tm:desc="%s" tm:target="%s" tm:cts_project="%s">%s
  </tm:request>
</tm:root>`,
		escapeXML(reqType),
		escapeXML(description),
		escapeXML(target),
		escapeXML(project),
		task)
}

// parseCreateTransportResponse extracts the transport number from the XML response.
// The response format is:
//
//	<tm:root xmlns:tm="http://www.sap.com/cts/adt/tm">
//	  <tm:request tm:number="DEVK900123" .../>
//	</tm:root>
//
// Falls back to plain-text parsing for older systems.
func parseCreateTransportResponse(data []byte) (string, error) {
	// Strip namespace prefixes for easier parsing
	xmlStr := string(data)
	xmlStr = strings.ReplaceAll(xmlStr, "tm:", "")

	type request struct {
		Number string `xml:"number,attr"`
	}
	type root struct {
		Request *request `xml:"request"`
	}

	var resp root
	if err := xml.Unmarshal([]byte(xmlStr), &resp); err == nil && resp.Request != nil && resp.Request.Number != "" {
		return strings.TrimSpace(resp.Request.Number), nil
	}

	// Fallback: plain text or URL response (older systems)
	text := strings.TrimSpace(string(data))
	if text == "" {
		return "", fmt.Errorf("empty response from create transport")
	}

	// If response is a URL, extract transport number from the end
	parts := strings.Split(text, "/")
	candidate := strings.TrimSpace(parts[len(parts)-1])
	if len(candidate) >= 10 {
		return candidate, nil
	}

	return text, nil
}

// ReleaseTransportV2 releases a transport request with options
func (c *Client) ReleaseTransportV2(ctx context.Context, number string, opts ReleaseTransportOptions) error {
	// Safety check
	if err := c.config.Safety.CheckTransport(number, "ReleaseTransport", true); err != nil {
		return err
	}

	if number == "" {
		return fmt.Errorf("transport number is required")
	}

	// Determine release action
	action := "newreleasejobs"
	if opts.IgnoreLocks {
		action = "relwithignlock"
	}
	if opts.SkipATC {
		action = "relObjigchkatc"
	}

	number = strings.ToUpper(number)
	path := fmt.Sprintf("/sap/bc/adt/cts/transportrequests/%s/%s", number, action)

	// The answer to a plain release that could not lock everything is a
	// question ("release anyway?"); relwithignlock is the answer, and ADT
	// refuses it without the tm:root document its own client sends back.
	opts2 := &RequestOptions{
		Method: http.MethodPost,
		Accept: acceptTransportOrganizerV1,
	}
	if action != "newreleasejobs" {
		opts2.ContentType = acceptTransportOrganizerV1
		opts2.Body = []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>`+
			`<tm:root xmlns:tm="http://www.sap.com/cts/adt/tm" tm:useraction="%s" tm:number="%s"/>`,
			escapeXML(action), escapeXML(number)))
	}
	resp, err := c.transport.Request(ctx, path, opts2)
	if err != nil {
		return fmt.Errorf("releasing transport %s: %w", number, err)
	}

	reports, err := parseReleaseReports(resp.Body)
	if err != nil {
		return fmt.Errorf("releasing transport %s: %w", number, err)
	}
	return releaseOutcome(number, reports)
}

// releaseOutcome turns a release answer into an error unless it says the
// request was released. ADT answers HTTP 200 either way: a request whose
// objects are locked elsewhere comes back with status relwithignlock and the
// locks listed, and nothing is released. An answer with no report at all
// keeps the old reading, success on the HTTP status alone.
func releaseOutcome(number string, reports []releaseReport) error {
	if len(reports) == 0 {
		return nil
	}
	var details []string
	for _, r := range reports {
		if r.Status == "released" {
			return nil
		}
		if t := strings.TrimSpace(strings.Join(strings.Fields(r.StatusText), " ")); t != "" {
			details = append(details, t)
		}
		for _, m := range r.Messages {
			details = append(details, fmt.Sprintf("[%s] %s", m.Type, m.Text))
		}
	}
	msg := fmt.Sprintf("transport %s was not released (status %s)", number, reports[0].Status)
	if len(details) > 0 {
		msg += ": " + strings.Join(details, "; ")
	}
	if reports[0].Status == "relwithignlock" {
		msg += " -- to release it anyway, repeat with ignore_locks"
	}
	return fmt.Errorf("%s", msg)
}

// DeleteTransport deletes a transport request
func (c *Client) DeleteTransport(ctx context.Context, number string) error {
	// Safety check
	if err := c.config.Safety.CheckTransport(number, "DeleteTransport", true); err != nil {
		return err
	}

	if number == "" {
		return fmt.Errorf("transport number is required")
	}

	path := fmt.Sprintf("/sap/bc/adt/cts/transportrequests/%s", strings.ToUpper(number))

	_, err := c.transport.Request(ctx, path, &RequestOptions{
		Method: http.MethodDelete,
		Accept: acceptTransportOrganizerV1,
	})
	if err != nil {
		return fmt.Errorf("deleting transport %s: %w", number, err)
	}

	return nil
}
