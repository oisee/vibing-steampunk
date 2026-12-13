package main

import (
	"strings"
	"testing"
)

// vsp execute's help shows the channels a value really comes back by, not
// WRITE, which a test method has no list for.
func TestExecuteHelpShowsTheReturnChannels(t *testing.T) {
	if strings.Contains(executeCmd.Long, `vsp execute "WRITE`) || strings.Contains(executeCmd.Long, `"WRITE sy-datum."`) {
		t.Error("execute help still shows WRITE as an example")
	}
	for _, want := range []string{"lv_result", "RETURN_VALUE(", "cl_abap_unit_assert=>fail"} {
		if !strings.Contains(executeCmd.Long, want) {
			t.Errorf("execute help does not mention %q", want)
		}
	}
}
