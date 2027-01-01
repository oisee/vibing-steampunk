package adt

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCloneFunctionModule(t *testing.T) {
	var created, written, metadata string
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Query().Get("_action") == "LOCK":
			w.Header().Set("Content-Type", "application/vnd.sap.as+xml")
			_, _ = io.WriteString(w, testLockXML)
		case r.Method == http.MethodPost && strings.HasSuffix(strings.ToLower(r.URL.Path), "/groups/zdemo_fg/fmodules"):
			b, _ := io.ReadAll(r.Body)
			created = string(b)
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPut && strings.HasSuffix(strings.ToLower(r.URL.Path), "/fmodules/z_demo_copy/source/main"):
			b, _ := io.ReadAll(r.Body)
			written = string(b)
		case r.Method == http.MethodPut && strings.HasSuffix(strings.ToLower(r.URL.Path), "/fmodules/z_demo_copy"):
			b, _ := io.ReadAll(r.Body)
			metadata = string(b)
		case r.Method == http.MethodGet && strings.HasSuffix(strings.ToLower(r.URL.Path), "/source/main"):
			_, _ = io.WriteString(w, "FUNCTION z_demo_call\n  IMPORTING VALUE(iv_n) TYPE i.\n  \" as in Z_DEMO_CALL\nENDFUNCTION.\n")
		case r.Method == http.MethodGet && strings.Contains(strings.ToLower(r.URL.Path), "/fmodules/"):
			typ := "rfc"
			if strings.HasSuffix(strings.ToLower(r.URL.Path), "z_demo_copy") {
				typ = "normal"
			}
			_, _ = io.WriteString(w, functionModuleMetadataXML(&FunctionModuleInfo{Name: "Z_DEMO", Group: "ZDEMO_FG"}, typ))
		}
	})

	res, err := client.CloneFunctionModule(context.Background(), CloneFunctionModuleOptions{
		SourceGroup: "ZDEMO_FG", SourceName: "z_demo_call", TargetName: "z_demo_copy", PackageName: "$TMP",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Success || res.TargetName != "Z_DEMO_COPY" {
		t.Errorf("result = %+v", res)
	}
	if !strings.Contains(created, `"Z_DEMO_COPY"`) {
		t.Errorf("creation document: %s", created)
	}
	if !strings.HasPrefix(written, "FUNCTION Z_DEMO_COPY\n") || !strings.Contains(written, "as in Z_DEMO_CALL") {
		t.Errorf("written source: %s", written)
	}
	if !strings.Contains(metadata, `processingType="rfc"`) {
		t.Errorf("the copy must stay remote-enabled: %s", metadata)
	}
}

func TestCreateFunctionModuleNeedsItsGroup(t *testing.T) {
	rec := &adtRecorder{}
	client := newStubbedClient(t, rec, func(http.ResponseWriter, *http.Request) {
		t.Error("nothing may be sent without a function group")
	})
	err := client.CreateObject(context.Background(), CreateObjectOptions{
		ObjectType: ObjectTypeFunctionMod, Name: "Z_DEMO_NEW", Description: "Demo", PackageName: "$TMP",
	})
	if err == nil || !strings.Contains(err.Error(), "names no function group") {
		t.Errorf("err = %v", err)
	}
}

func TestCloneFunctionModuleRefusesAnUpdateModule(t *testing.T) {
	client := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost || r.Method == http.MethodPut {
			t.Errorf("nothing may be written: %s %s", r.Method, r.URL.Path)
		}
		if strings.Contains(strings.ToLower(r.URL.Path), "/fmodules/") {
			_, _ = io.WriteString(w, functionModuleMetadataXML(&FunctionModuleInfo{Name: "Z_DEMO", Group: "ZDEMO_FG"}, "update"))
		}
	})
	_, err := client.CloneFunctionModule(context.Background(), CloneFunctionModuleOptions{
		SourceGroup: "ZDEMO_FG", SourceName: "Z_DEMO", TargetName: "Z_DEMO_COPY", PackageName: "$TMP",
	})
	if err == nil || !strings.Contains(err.Error(), `"update"`) {
		t.Errorf("err = %v", err)
	}
}
