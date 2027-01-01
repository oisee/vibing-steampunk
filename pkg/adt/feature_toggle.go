package adt

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// FeatureToggle is the state of a feature toggle (FTG2): "on", "off" or "undefined".
type FeatureToggle struct {
	Name string `json:"name"`
	// ClientState holds in the logon client, UserState for the logon user.
	ClientState     string                `json:"clientState"`
	ClientChangedBy string                `json:"clientChangedBy,omitempty"`
	ClientChangedOn string                `json:"clientChangedOn,omitempty"`
	UserState       string                `json:"userState"`
	ClientStates    []FeatureToggleClient `json:"clientStates"`
	UserStates      []FeatureToggleUser   `json:"userStates"`
}

// FeatureToggleClient is a toggle's state in one client.
type FeatureToggleClient struct {
	Client      string `json:"client"`
	Description string `json:"description,omitempty"`
	State       string `json:"state"`
}

// FeatureToggleUser is a toggle's state for one user.
type FeatureToggleUser struct {
	Client string `json:"client"`
	User   string `json:"user"`
	State  string `json:"state"`
}

// GetFeatureToggle reads the state of a feature toggle.
func (c *Client) GetFeatureToggle(ctx context.Context, name string) (*FeatureToggle, error) {
	if err := c.checkSafety(OpRead, "GetFeatureToggle"); err != nil {
		return nil, err
	}
	resp, err := c.transport.Request(ctx, "/sap/bc/adt/sfw/featuretoggles/"+url.PathEscape(name)+"/states", &RequestOptions{
		Method: http.MethodGet,
		Accept: "application/vnd.sap.adt.states.v1+asjson",
	})
	if err != nil {
		return nil, fmt.Errorf("reading feature toggle %s: %w", name, err)
	}
	// SAP's keys are the ABAP component names.
	var doc struct {
		States *struct {
			Name            string `json:"NAME"`
			ClientState     string `json:"CLIENT_STATE"`
			ClientChangedBy string `json:"CLIENT_CHANGED_BY"`
			ClientChangedOn string `json:"CLIENT_CHANGED_ON"`
			UserState       string `json:"USER_STATE"`
			ClientStates    []struct {
				Client      string `json:"CLIENT"`
				Description string `json:"DESCRIPTION"`
				State       string `json:"STATE"`
			} `json:"CLIENT_STATES"`
			UserStates []struct {
				Client string `json:"CLIENT"`
				User   string `json:"USER"`
				State  string `json:"STATE"`
			} `json:"USER_STATES"`
		} `json:"STATES"`
	}
	if err := json.Unmarshal(resp.Body, &doc); err != nil {
		return nil, fmt.Errorf("parsing feature toggle %s: %w", name, err)
	}
	if doc.States == nil {
		return nil, fmt.Errorf("parsing feature toggle %s: no STATES in the answer", name)
	}
	s := doc.States
	t := &FeatureToggle{
		Name: s.Name, ClientState: s.ClientState, ClientChangedBy: s.ClientChangedBy, ClientChangedOn: s.ClientChangedOn,
		UserState: s.UserState, ClientStates: []FeatureToggleClient{}, UserStates: []FeatureToggleUser{},
	}
	for _, x := range s.ClientStates {
		t.ClientStates = append(t.ClientStates, FeatureToggleClient(x))
	}
	for _, x := range s.UserStates {
		t.UserStates = append(t.UserStates, FeatureToggleUser(x))
	}
	return t, nil
}
