package adt

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"testing"
)

func TestRunATCCheckReportsToolFailures(t *testing.T) {
	const infos = `<atcworklist:infos><atcinfo:info xmlns:atcinfo="http://www.sap.com/adt/atc/info"><atcinfo:type>TOOL_FAILURE</atcinfo:type>` +
		`<atcinfo:description>Check not executable, due to missing prerequisites</atcinfo:description></atcinfo:info>` +
		`<atcinfo:info xmlns:atcinfo="http://www.sap.com/adt/atc/info"><atcinfo:type>FINDING_STATS</atcinfo:type><atcinfo:description>0,0,0</atcinfo:description></atcinfo:info></atcworklist:infos>`
	const ns = ` xmlns:atcworklist="http://www.sap.com/adt/atc/worklist"`
	for name, tc := range map[string]struct {
		run, worklist string
		want          []string
	}{
		"in both answers":      {infos, infos, []string{"Check not executable, due to missing prerequisites"}},
		"in the run only":      {infos, "", []string{"Check not executable, due to missing prerequisites"}},
		"in the worklist only": {"", infos, []string{"Check not executable, due to missing prerequisites"}},
		"none":                 {"", "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			c := newStubbedClient(t, &adtRecorder{}, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/sap/bc/adt/atc/customizing":
					_, _ = io.WriteString(w, `<customizing><properties><property name="systemCheckVariant" value="DEFAULT"/></properties></customizing>`)
				case "/sap/bc/adt/atc/worklists":
					_, _ = io.WriteString(w, "WL1")
				case "/sap/bc/adt/atc/runs":
					_, _ = io.WriteString(w, `<atcworklist:worklistRun`+ns+`><atcworklist:worklistId>WL1</atcworklist:worklistId>`+tc.run+`</atcworklist:worklistRun>`)
				case "/sap/bc/adt/atc/worklists/WL1":
					_, _ = io.WriteString(w, `<atcworklist:worklist atcworklist:id="WL1"`+ns+`><atcworklist:objects/>`+tc.worklist+`</atcworklist:worklist>`)
				}
			})
			got, err := c.RunATCCheck(context.Background(), "/sap/bc/adt/oo/classes/zcl_demo", "", 100)
			if err != nil || !reflect.DeepEqual(got.ToolFailures, tc.want) {
				t.Errorf("got %+v, err %v, want %v", got, err, tc.want)
			}
		})
	}
}
