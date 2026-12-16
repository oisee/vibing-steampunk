package abaplint

import "testing"

func TestParseCheck(t *testing.T) {
	good := `CLASS zcl_demo_good DEFINITION PUBLIC FINAL CREATE PUBLIC.
  PUBLIC SECTION.
    METHODS run IMPORTING iv_x TYPE i RETURNING VALUE(rv_y) TYPE i.
ENDCLASS.

CLASS zcl_demo_good IMPLEMENTATION.
  METHOD run.
    DATA: lt_tab TYPE STANDARD TABLE OF i WITH EMPTY KEY,
          lv_s   TYPE string.
    rv_y = iv_x * ( 2 + lines( lt_tab ) ).
    lv_s = |{ rv_y } and { lt_tab[ 1 ] }|. " a comment
    cl_demo=>show( lv_s ).
  ENDMETHOD.
ENDCLASS.`
	problems, n := ParseCheck(good)
	if len(problems) != 0 {
		t.Errorf("good source: %+v", problems)
	}
	if n < 10 {
		t.Errorf("good source: %d statements", n)
	}

	cases := []struct {
		name, source, kind string
		row                int
	}{
		{"unbalanced", "REPORT zdemo.\nWRITE ( 'x'.\n", ProblemUnbalanced, 2},
		{"closing first", "REPORT zdemo.\nlv_x = ) 1 (.\n", ProblemUnbalanced, 2},
		{"bracket", "REPORT zdemo.\nlv_x = lt_tab[ 1.\n", ProblemUnbalanced, 2},
		{"no period", "REPORT zdemo.\nlv_x = 1\n", ProblemUnterminated, 2},
		{"chain left open", "REPORT zdemo.\nDATA: a TYPE i,\n", ProblemUnterminated, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			problems, _ := ParseCheck(c.source)
			if len(problems) != 1 || problems[0].Kind != c.kind || problems[0].Row != c.row {
				t.Fatalf("got %+v, want one %q at row %d", problems, c.kind, c.row)
			}
		})
	}

	// A trailing comment after the last period is not an open statement.
	if p, _ := ParseCheck("REPORT zdemo.\n* the end\n\" really\n"); len(p) != 0 {
		t.Errorf("trailing comments: %+v", p)
	}
	// Native SQL is not ABAP: its parentheses are not counted.
	amdp := "CLASS zcl_demo_amdp IMPLEMENTATION.\nMETHOD m BY DATABASE PROCEDURE FOR HDB LANGUAGE SQLSCRIPT.\nx = select ( from y;\nENDMETHOD.\nENDCLASS.\n"
	if p, _ := ParseCheck(amdp); len(p) != 0 {
		t.Errorf("AMDP: %+v", p)
	}
}
