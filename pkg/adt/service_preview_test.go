package adt

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const previewBindingV4XML = `<?xml version="1.0" encoding="utf-8"?>
<srvb:serviceBinding xmlns:srvb="http://www.sap.com/adt/ddic/ServiceBindings" xmlns:adtcore="http://www.sap.com/adt/core" srvb:published="false" adtcore:name="ZSCLI_UITEST_B" adtcore:type="SRVB/SVB" adtcore:version="active">
<srvb:services srvb:name="ZSCLI_UITEST_B"><srvb:content srvb:version="0001" srvb:releaseState="NOT_RELEASED"><srvb:serviceDefinition adtcore:type="SRVD/SRV" adtcore:name="ZSCLI_UITEST_D"/></srvb:content></srvb:services>
<srvb:binding srvb:type="ODATA" srvb:version="V4" srvb:category="0"><srvb:implementation adtcore:name="ZSCLI_UITEST_B"/></srvb:binding>
</srvb:serviceBinding>`

const previewGroupV4XML = `<?xml version="1.0" encoding="UTF-8"?>
<odatav4:serviceGroup xmlns:odatav4="http://www.sap.com/categories/odatav4" odatav4:published="false" adtcore:name="ZSCLI_UITEST_B" xmlns:adtcore="http://www.sap.com/adt/core">
<odatav4:services odatav4:repositoryId="SRVD" odatav4:serviceId="ZSCLI_UITEST_B" odatav4:serviceVersion="0001" odatav4:serviceUrl="/sap/opu/odata4/sap/zscli_uitest_b/srvd/sap/zscli_uitest_b/0001/">
<serviceInfo:serviceInformation xmlns:serviceInfo="http://www.sap.com/categories/serviceinformation" serviceInfo:name="ZSCLI_UITEST_B" serviceInfo:version="0001"><serviceInfo:collection serviceInfo:name="StatA" serviceInfo:isLeading="false"/></serviceInfo:serviceInformation>
</odatav4:services></odatav4:serviceGroup>`

const previewGroupV2XML = `<?xml version="1.0" encoding="utf-8"?>
<odatav2:serviceList xmlns:odatav2="http://www.sap.com/categories/odatav2">
<odatav2:services odatav2:serviceId="YMU_RAP_UI_TRAVEL_O2" odatav2:serviceVersion="0001" odatav2:serviceUrl="/sap/opu/odata/sap/YMU_RAP_UI_TRAVEL_O2" odatav2:published="true">
<serviceInfo:serviceInformation serviceInfo:name="YMU_RAP_UI_TRAVEL_O2" serviceInfo:version="0001" serviceInfo:url="https://web.example.local:443/sap/bc/bsp/sap/feap_odatav2_i/index.html" xmlns:serviceInfo="http://www.sap.com/categories/serviceinformation">
<serviceInfo:collection serviceInfo:name="Country"/>
<serviceInfo:collection serviceInfo:name="Travel"><serviceInfo:navigation serviceInfo:name="to_Agency" serviceInfo:target="Agency"/><serviceInfo:navigation serviceInfo:name="to_Booking" serviceInfo:target="Booking"/><serviceInfo:navigation serviceInfo:name="to_Currency" serviceInfo:target="Currency"/></serviceInfo:collection>
</serviceInfo:serviceInformation></odatav2:services></odatav2:serviceList>`

// previewServer answers one binding and, for the expected query, its service group.
func previewServer(t *testing.T, binding, groupPath, service, definition, group string, opts ...Option) *Client {
	return newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case strings.HasPrefix(r.URL.Path, "/sap/bc/adt/businessservices/bindings/"):
			_, _ = io.WriteString(w, binding)
		case r.URL.Path == groupPath && q.Get("servicename") == service && q.Get("serviceversion") == "0001" && q.Get("srvdname") == definition:
			_, _ = io.WriteString(w, group)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}, opts...)
}

func TestGetServicePreview_V4(t *testing.T) {
	client := previewServer(t, previewBindingV4XML, "/sap/bc/adt/businessservices/odatav4/ZSCLI_UITEST_B", "ZSCLI_UITEST_B", "ZSCLI_UITEST_D", previewGroupV4XML)
	ctx := context.Background()

	got, err := client.GetServicePreview(ctx, "zscli_uitest_b", "StatA")
	if err != nil {
		t.Fatal(err)
	}
	want := []ServicePreview{{
		Service: "ZSCLI_UITEST_B", Version: "0001", EntitySets: []string{"StatA"},
		ServiceURL: "/sap/opu/odata4/sap/zscli_uitest_b/srvd/sap/zscli_uitest_b/0001/",
		PreviewURL: client.config.BaseURL + "/sap/bc/adt/businessservices/odatav4/feap/" +
			"C%C2%87u%C2%84C%C2%83%C2%84%C2%89C%C2%83xu%C2%88uHC%C2%87u%C2%84C%C2%8E%C2%87w%C2%80%7Ds%C2%89%7D%C2%88y%C2%87%C2%88svC%C2%87%C2%86%C2%8AxC%C2%87u%C2%84C%C2%8E%C2%87w%C2%80%7Ds%C2%89%7D%C2%88y%C2%87%C2%88svCDDDEC77g%C2%88u%C2%88U777777ngW%60%5Dsi%5DhYghsV77DDDE77ngW%60%5Dsi%5DhYghsV" +
			"/flp.html?sap-client=001&sap-ui-language=EN&sap-ui-xx-viewCache=false#app-preview",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("preview =\n%+v, want\n%+v", got, want)
	}

	got, err = client.GetServicePreview(ctx, "ZSCLI_UITEST_B", "")
	if err != nil || len(got) != 1 || got[0].PreviewURL != "" || len(got[0].EntitySets) != 1 {
		t.Errorf("without an entity set = %+v, %v", got, err)
	}
	if _, err := client.GetServicePreview(ctx, "ZSCLI_UITEST_B", "Nope"); err == nil || !strings.Contains(err.Error(), "StatA") {
		t.Errorf("an unknown entity set must name the known ones, got %v", err)
	}
}

func TestGetServicePreview_V2(t *testing.T) {
	binding := strings.NewReplacer("ZSCLI_UITEST_B", "YMU_RAP_UI_TRAVEL_O2", "ZSCLI_UITEST_D", "YMU_RAP_UI_TRAVEL", `"V4"`, `"V2"`).Replace(previewBindingV4XML)
	client := previewServer(t, binding, "/sap/bc/adt/businessservices/odatav2/YMU_RAP_UI_TRAVEL_O2", "YMU_RAP_UI_TRAVEL_O2", "YMU_RAP_UI_TRAVEL", previewGroupV2XML)

	got, err := client.GetServicePreview(context.Background(), "YMU_RAP_UI_TRAVEL_O2", "Travel")
	if err != nil || len(got) != 1 {
		t.Fatalf("preview = %+v, %v", got, err)
	}
	want := "https://web.example.local:443/sap/bc/adt/businessservices/odatav2/feap?feapParams=" +
		"maisfUdsi%5DshfUjY%60scF77h%C2%86u%C2%8Ay%C2%8077%C2%88%C2%83sU%7By%C2%82w%C2%8DTT%C2%88%C2%83sV%C2%83%C2%83%7F%7D%C2%82%7BTT%C2%88%C2%83sW%C2%89%C2%86%C2%86y%C2%82w%C2%8D77U%7By%C2%82w%C2%8DTTV%C2%83%C2%83%7F%7D%C2%82%7BTTW%C2%89%C2%86%C2%86y%C2%82w%C2%8D77maisfUdsi%5DshfUjY%60scFsjUb77DDDE"
	if got[0].PreviewURL != want {
		t.Errorf("url = %s, want %s", got[0].PreviewURL, want)
	}
}

func TestGetServicePreview_Refusals(t *testing.T) {
	ctx := context.Background()
	sql := strings.Replace(previewBindingV4XML, `srvb:type="ODATA" srvb:version="V4"`, `srvb:type="SQL" srvb:version="1"`, 1)
	if _, err := previewServer(t, sql, "", "", "", "").GetServicePreview(ctx, "ZSCLI_UITEST_B", ""); err == nil || !strings.Contains(err.Error(), "only OData") {
		t.Errorf("an SQL binding: %v", err)
	}

	client := newStubbedClient(t, &adtRecorder{}, func(http.ResponseWriter, *http.Request) { t.Error("a refused read sent a request") })
	client.config.Safety.DisallowedOps = "R"
	if _, err := client.GetServicePreview(ctx, "ZSCLI_UITEST_B", ""); err == nil {
		t.Error("a disallowed read was not refused")
	}
}
