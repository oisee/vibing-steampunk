package adt

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const tableSettingsMedia = "application/vnd.sap.adt.table.settings.v2+xml"

// TableSettings holds the writable fields of a TABL/DTT document.
type TableSettings struct {
	DataClass string `xml:"dataClassCategory" json:"dataClassCategory"`
	Size      string `xml:"sizeCategory" json:"sizeCategory"`
	Buffering struct {
		Allowed       string `xml:"allowed" json:"allowed"`
		Type          string `xml:"type" json:"type"`
		AreaKeyFields int    `xml:"areaKeyFields" json:"areaKeyFields"`
	} `xml:"buffering" json:"buffering"`
	Storage     string `xml:"storageType" json:"storageType"`
	Sharing     string `xml:"sharingType" json:"sharingType"`
	LoadUnit    string `xml:"loadUnit" json:"loadUnit"`
	Translation struct {
		Value       string `xml:"value,attr" json:"value"`
		Visible     bool   `xml:"isVisible,attr" json:"isVisible"`
		Editable    bool   `xml:"isEditable,attr" json:"isEditable"`
		Granularity string `xml:"granularity,attr" json:"granularity"`
	} `xml:"translation" json:"translation"`
	Logging        bool  `xml:"loggingEnabled" json:"loggingEnabled"`
	WritableByAMDP *bool `xml:"isWritableByAMDP" json:"isWritableByAMDP,omitempty"`
}

type settingsDocument struct {
	XMLName     xml.Name `xml:"http://www.sap.com/dictionary/table/settings tableSettings"`
	Name        string   `xml:"name,attr"`
	Description string   `xml:"description,attr"`
	TableSettings
}

func settingsPath(name string) string {
	return "/sap/bc/adt/ddic/db/settings/" + url.PathEscape(strings.ToLower(name))
}

func (c *Client) readSettings(ctx context.Context, name string, locked bool) (*settingsDocument, string, error) {
	opts := &RequestOptions{Method: http.MethodGet, Accept: tableSettingsMedia, Stateful: locked}
	if locked {
		opts.Query = url.Values{"version": {"inactive"}}
	}
	resp, err := c.transport.Request(ctx, settingsPath(name), opts)
	if err != nil {
		return nil, "", err
	}
	var doc settingsDocument
	if err := xml.Unmarshal(resp.Body, &doc); err != nil {
		return nil, "", err
	}
	if !strings.EqualFold(doc.Name, name) {
		return nil, "", fmt.Errorf("expected settings for %s, received %s", name, doc.Name)
	}
	return &doc, resp.Headers.Get("ETag"), nil
}

func (c *Client) GetTableSettings(ctx context.Context, name string) (*TableSettings, error) {
	if err := c.checkSafety(OpRead, "GetTableSettings"); err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("table name is required")
	}
	doc, _, err := c.readSettings(ctx, name, false)
	if err != nil {
		return nil, err
	}
	return &doc.TableSettings, nil
}

// SAP replaces the settings, so include unchanged fields and keep optional false values.
func (d *settingsDocument) body() []byte {
	b, tr := d.Buffering, d.Translation
	amdp := ""
	if d.WritableByAMDP != nil {
		amdp = fmt.Sprintf("<ts:isWritableByAMDP>%t</ts:isWritableByAMDP>", *d.WritableByAMDP)
	}
	return []byte(fmt.Sprintf(`<ts:tableSettings xmlns:ts="http://www.sap.com/dictionary/table/settings" xmlns:adtcore="http://www.sap.com/adt/core" adtcore:name="%s" adtcore:type="TABL/DTT" adtcore:description="%s">
<ts:dataClassCategory>%s</ts:dataClassCategory><ts:sizeCategory>%s</ts:sizeCategory>
<ts:buffering><ts:allowed>%s</ts:allowed><ts:type>%s</ts:type><ts:areaKeyFields>%d</ts:areaKeyFields></ts:buffering>
<ts:storageType>%s</ts:storageType><ts:sharingType>%s</ts:sharingType><ts:loadUnit>%s</ts:loadUnit>
<ts:translation ts:value="%s" ts:isVisible="%t" ts:isEditable="%t" ts:granularity="%s"/>
<ts:loggingEnabled>%t</ts:loggingEnabled>%s</ts:tableSettings>`,
		escapeXML(d.Name), escapeXML(d.Description), escapeXML(d.DataClass), escapeXML(d.Size),
		escapeXML(b.Allowed), escapeXML(b.Type), b.AreaKeyFields, escapeXML(d.Storage), escapeXML(d.Sharing), escapeXML(d.LoadUnit),
		escapeXML(tr.Value), tr.Visible, tr.Editable, escapeXML(tr.Granularity), d.Logging, amdp))
}

func (c *Client) UpdateTableSettings(ctx context.Context, name string, changes map[string]any, transport string) (err error) {
	if err = c.checkSafety(OpUpdate, "UpdateTableSettings"); err != nil {
		return err
	}
	if err = c.checkSafety(OpRead, "GetTableSettings"); err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" || len(changes) == 0 {
		return fmt.Errorf("table name and settings are required")
	}
	table := "/sap/bc/adt/ddic/tables/" + url.PathEscape(strings.ToLower(name))
	if err = c.checkMutation(ctx, MutationContext{Op: OpUpdate, OpName: "UpdateTableSettings", ObjectURL: table, Transport: transport}); err != nil {
		return err
	}
	if c.config.Safety.DryRun {
		return fmt.Errorf("dry run: table settings unchanged")
	}
	path := settingsPath(name)
	lock, err := c.LockObject(ctx, path, "MODIFY")
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, c.UnlockObject(cleanup, path, lock.LockHandle))
	}()
	doc, etag, err := c.readSettings(ctx, name, true)
	if err != nil {
		return err
	}
	if doc.Description == "" || doc.Translation.Granularity == "" || etag == "" {
		return fmt.Errorf("incomplete table settings or missing ETag")
	}
	patch, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	hasAMDP := doc.WritableByAMDP != nil
	decoder := json.NewDecoder(bytes.NewReader(patch))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&doc.TableSettings); err != nil {
		return fmt.Errorf("invalid settings: %w", err)
	}
	if hasAMDP != (doc.WritableByAMDP != nil) {
		return fmt.Errorf("isWritableByAMDP must match the system's settings format")
	}
	query := url.Values{"lockHandle": {lock.LockHandle}}
	if transport != "" {
		query.Set("corrNr", transport)
	}
	_, err = c.transport.Request(ctx, path, &RequestOptions{Method: http.MethodPut, Stateful: true, Query: query,
		Accept: tableSettingsMedia, ContentType: tableSettingsMedia, Headers: map[string]string{"If-Match": etag}, Body: doc.body()})
	return err
}
