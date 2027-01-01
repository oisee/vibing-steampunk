package adt

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestGetFeatureToggle(t *testing.T) {
	c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sap/bc/adt/sfw/featuretoggles/ZDEMO_TOGGLE/states":
			_, _ = io.WriteString(w, `{"STATES":{"NAME":"ZDEMO_TOGGLE","CLIENT_STATE":"off","CLIENT_CHANGED_BY":"","CLIENT_CHANGED_ON":"","USER_STATE":"undefined",`+
				`"CLIENT_STATES":[{"CLIENT":"000","DESCRIPTION":"SAP SE","STATE":"off"},{"CLIENT":"100","DESCRIPTION":"Demo","STATE":"on"}],"USER_STATES":[]}}`)
		case "/sap/bc/adt/sfw/featuretoggles/ZDEMO_OTHER/states":
			_, _ = io.WriteString(w, `{}`)
		}
	})
	got, err := c.GetFeatureToggle(context.Background(), "ZDEMO_TOGGLE")
	want := &FeatureToggle{
		Name: "ZDEMO_TOGGLE", ClientState: "off", UserState: "undefined",
		ClientStates: []FeatureToggleClient{{"000", "SAP SE", "off"}, {"100", "Demo", "on"}},
		UserStates:   []FeatureToggleUser{},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, err %v", got, err)
	}
	if _, err := c.GetFeatureToggle(context.Background(), "ZDEMO_OTHER"); err == nil || !strings.Contains(err.Error(), "no STATES") {
		t.Errorf("err = %v", err)
	}
}
