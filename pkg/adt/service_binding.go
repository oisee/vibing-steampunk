package adt

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// --- Service Binding Publish/Unpublish Operations ---

// PublishResult represents the result of a publish/unpublish operation.
type PublishResult struct {
	Severity  string `json:"severity"`
	ShortText string `json:"shortText"`
	LongText  string `json:"longText"`
}

// PublishServiceBinding publishes a service binding to make it available as OData service.
// serviceName is the service binding name (e.g., "ZTRAVEL_SB")
// serviceVersion is typically "0001"
func (c *Client) PublishServiceBinding(ctx context.Context, serviceName string, serviceVersion string) (*PublishResult, error) {
	return c.publishUnpublishServiceBinding(ctx, "publishjobs", serviceName, serviceVersion)
}

// UnpublishServiceBinding unpublishes a service binding.
func (c *Client) UnpublishServiceBinding(ctx context.Context, serviceName string, serviceVersion string) (*PublishResult, error) {
	return c.publishUnpublishServiceBinding(ctx, "unpublishjobs", serviceName, serviceVersion)
}

func (c *Client) publishUnpublishServiceBinding(ctx context.Context, action, serviceName, serviceVersion string) (*PublishResult, error) {
	// Publishing or unpublishing activates or removes an OData service in
	// the gateway: an object change, refused under --read-only before any
	// request. Here rather than in a handler, so every caller is covered.
	opName := "PublishServiceBinding"
	if action == "unpublishjobs" {
		opName = "UnpublishServiceBinding"
	}
	if err := c.checkSafety(OpUpdate, opName); err != nil {
		return nil, err
	}
	if serviceVersion == "" {
		serviceVersion = "0001"
	}

	params := url.Values{}
	params.Set("servicename", serviceName)
	params.Set("serviceversion", serviceVersion)

	body := fmt.Sprintf(`<adtcore:objectReferences xmlns:adtcore="http://www.sap.com/adt/core">
  <adtcore:objectReference adtcore:name="%s"/>
</adtcore:objectReferences>`, escapeXML(serviceName))

	path := fmt.Sprintf("/sap/bc/adt/businessservices/odatav2/%s", action)

	resp, err := c.transport.Request(ctx, path, &RequestOptions{
		Method:      http.MethodPost,
		Query:       params,
		Body:        []byte(body),
		ContentType: "application/*",
		Accept:      "application/*",
	})
	if err != nil {
		return nil, fmt.Errorf("%s service binding: %w", action, err)
	}

	return parsePublishResult(resp.Body)
}

func parsePublishResult(data []byte) (*PublishResult, error) {
	type publishData struct {
		Severity  string `xml:"SEVERITY"`
		ShortText string `xml:"SHORT_TEXT"`
		LongText  string `xml:"LONG_TEXT"`
	}
	type values struct {
		Data publishData `xml:"DATA"`
	}
	type abapResponse struct {
		Values values `xml:"values"`
	}

	var resp abapResponse
	if err := xml.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("parsing publish response: %w", err)
	}

	return &PublishResult{
		Severity:  resp.Values.Data.Severity,
		ShortText: resp.Values.Data.ShortText,
		LongText:  resp.Values.Data.LongText,
	}, nil
}

// --- Service Binding Preview ---

// ServicePreview is one service of a binding as its ADT editor shows it: the
// service URL, the entity sets and the Fiori Elements preview of one of them.
type ServicePreview struct {
	Service    string   `json:"service"`
	Version    string   `json:"version"`
	ServiceURL string   `json:"serviceUrl"`
	EntitySets []string `json:"entitySets"`
	PreviewURL string   `json:"previewUrl,omitempty"`
}

// serviceGroupXML is an odatav4:serviceGroup or an odatav2:serviceList.
type serviceGroupXML struct {
	Name     string `xml:"name,attr"`
	Services []struct {
		ServiceID   string `xml:"serviceId,attr"`
		ServiceURL  string `xml:"serviceUrl,attr"`
		Information struct {
			Name        string `xml:"name,attr"`
			Version     string `xml:"version,attr"`
			URL         string `xml:"url,attr"`
			Collections []struct {
				Name        string `xml:"name,attr"`
				Navigations []struct {
					Name   string `xml:"name,attr"`
					Target string `xml:"target,attr"`
				} `xml:"navigation"`
			} `xml:"collection"`
		} `xml:"serviceInformation"`
	} `xml:"services"`
}

// GetServicePreview reads the service URLs and entity sets of an OData service
// binding. With entitySet it also builds the URL of the preview page; the page
// itself is not requested.
func (c *Client) GetServicePreview(ctx context.Context, bindingName, entitySet string) ([]ServicePreview, error) {
	if err := c.checkSafety(OpRead, "GetServicePreview"); err != nil {
		return nil, err
	}
	bindingName = strings.ToUpper(strings.TrimSpace(bindingName))
	if bindingName == "" {
		return nil, fmt.Errorf("service binding name is required")
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/businessservices/bindings/"+url.PathEscape(strings.ToLower(bindingName)), &RequestOptions{
		Method: http.MethodGet,
		Accept: "application/*",
	})
	if err != nil {
		return nil, fmt.Errorf("reading service binding %s: %w", bindingName, err)
	}
	var binding struct {
		Binding struct {
			Type    string `xml:"type,attr"`
			Version string `xml:"version,attr"`
		} `xml:"binding"`
		Services []struct {
			Name     string `xml:"name,attr"`
			Contents []struct {
				Version    string `xml:"version,attr"`
				Definition struct {
					Name string `xml:"name,attr"`
				} `xml:"serviceDefinition"`
			} `xml:"content"`
		} `xml:"services"`
	}
	if err := xml.Unmarshal(resp.Body, &binding); err != nil {
		return nil, fmt.Errorf("parsing service binding %s: %w", bindingName, err)
	}

	var path, accept string
	switch binding.Binding.Type + binding.Binding.Version {
	case "ODATAV2":
		path, accept = "odatav2", "application/*"
	case "ODATAV4":
		path, accept = "odatav4", "application/vnd.sap.adt.businessservices.odatav4.v2+xml"
	default:
		return nil, fmt.Errorf("service binding %s is %s %s: only OData V2 and V4 have a preview", bindingName, binding.Binding.Type, binding.Binding.Version)
	}

	previews := []ServicePreview{}
	var known []string
	found := false
	for _, service := range binding.Services {
		for _, content := range service.Contents {
			resp, err := c.transport.Request(ctx, "/sap/bc/adt/businessservices/"+path+"/"+url.PathEscape(bindingName), &RequestOptions{
				Method: http.MethodGet,
				Query:  url.Values{"servicename": {service.Name}, "serviceversion": {content.Version}, "srvdname": {content.Definition.Name}},
				Accept: accept,
			})
			if err != nil {
				return nil, fmt.Errorf("reading service %s of %s: %w", service.Name, bindingName, err)
			}
			var group serviceGroupXML
			if err := xml.Unmarshal(resp.Body, &group); err != nil {
				return nil, fmt.Errorf("parsing service %s of %s: %w", service.Name, bindingName, err)
			}
			for _, s := range group.Services {
				info := s.Information
				preview := ServicePreview{Service: s.ServiceID, Version: info.Version, ServiceURL: s.ServiceURL, EntitySets: []string{}}
				for _, set := range info.Collections {
					preview.EntitySets = append(preview.EntitySets, set.Name)
					if set.Name != entitySet || entitySet == "" {
						continue
					}
					found = true
					if path == "odatav4" {
						preview.PreviewURL = c.previewURLV4(s.ServiceURL, set.Name, info.Name, info.Version, group.Name)
						continue
					}
					var names, targets []string
					for _, n := range set.Navigations {
						names, targets = append(names, n.Name), append(targets, n.Target)
					}
					annotation := info.Name[:min(len(info.Name), 28)] + "_VAN"
					preview.PreviewURL = c.previewURLV2(info.URL, s.ServiceID, set.Name,
						strings.Join(names, "@@"), strings.Join(targets, "@@"), annotation, info.Version)
				}
				known = append(known, preview.EntitySets...)
				previews = append(previews, preview)
			}
		}
	}
	if entitySet != "" && !found {
		return nil, fmt.Errorf("service binding %s has no entity set %q; it has: %s", bindingName, entitySet, strings.Join(known, ", "))
	}
	return previews, nil
}

func (c *Client) previewURLV4(params ...string) string {
	query := url.Values{"sap-ui-xx-viewCache": {"false"}, "sap-ui-language": {"EN"}}
	if c.config.Language != "" {
		query.Set("sap-ui-language", c.config.Language)
	}
	if c.config.Client != "" {
		query.Set("sap-client", c.config.Client)
	}
	// The two empty parameters are the navigations, which V4 does not pass.
	params = append(params[:2:2], append([]string{"", ""}, params[2:]...)...)
	return strings.TrimSuffix(c.config.BaseURL, "/") + "/sap/bc/adt/businessservices/odatav4/feap/" +
		encodeFeapParams(params) + "/flp.html?" + query.Encode() + "#app-preview"
}

// previewURLV2 takes the host from serviceInfoURL when SAP sent one: ABAP Cloud
// serves the preview from another host than ADT.
func (c *Client) previewURLV2(serviceInfoURL string, params ...string) string {
	base := strings.TrimSuffix(c.config.BaseURL, "/")
	if u, err := url.Parse(serviceInfoURL); err == nil && u.Host != "" {
		base = u.Scheme + "://" + u.Host
	}
	return base + "/sap/bc/adt/businessservices/odatav2/feap?feapParams=" + encodeFeapParams(params)
}

// encodeFeapParams joins the parameters with ## and shifts every character by 20,
// the encoding the preview page decodes.
func encodeFeapParams(params []string) string {
	return url.QueryEscape(strings.Map(func(r rune) rune { return r + 20 }, strings.Join(params, "##")))
}
