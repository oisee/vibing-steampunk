package embedded

import (
	"regexp"
	"strings"
	"testing"
)

// abapStatements joins continuation lines and removes comments. Mask literals
// before matching, so quoted text cannot look like an APC statement or clause,
// and turn the chain colon into a space, so "WAIT: UP TO" reads as "WAIT UP TO".
func maskAPCLiterals(s string) string {
	runes := []rune(s)
	var quote rune
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if quote != 0 {
			runes[i] = ' '
			if quote == '|' && r == '\\' && i+1 < len(runes) {
				i++
				runes[i] = ' '
				continue
			}
			if r == quote {
				if i+1 < len(runes) && runes[i+1] == quote {
					i++
					runes[i] = ' '
				} else {
					quote = 0
				}
			}
			continue
		}
		if r == '\'' || r == '`' || r == '|' {
			quote = r
			runes[i] = ' '
		}
	}
	return strings.ToUpper(strings.ReplaceAll(string(runes), ":", " "))
}

var apcForbidden = []*regexp.Regexp{
	regexp.MustCompile(`^SUBMIT\b`),
	regexp.MustCompile(`^WAIT\s+(UP|FOR|UNTIL)\b`),
	regexp.MustCompile(`^COMMIT\s+WORK\s+AND\s+WAIT\b`),
	regexp.MustCompile(`^CALL\s+TRANSACTION\b`),
	regexp.MustCompile(`^LEAVE\s+TO\b`),
	regexp.MustCompile(`^CALL\s+FUNCTION\b.*\b(DESTINATION|STARTING\s+NEW\s+TASK|IN\s+BACKGROUND\s+TASK)\b`),
}

func forbiddenAPCStatements(src string) []string {
	var bad []string
	for _, statement := range abapStatements(src) {
		masked := maskAPCLiterals(statement)
		for _, pattern := range apcForbidden {
			if pattern.MatchString(masked) {
				bad = append(bad, statement)
				break
			}
		}
	}
	return bad
}

func TestAPCClassesUseNoForbiddenStatements(t *testing.T) {
	for _, obj := range GetObjects() {
		if obj.Type == "PROG" {
			continue
		}
		for _, statement := range forbiddenAPCStatements(obj.Source) {
			t.Errorf("%s: %q is forbidden in APC (APC_ILLEGAL_STATEMENT)", obj.Name, statement)
		}
	}
}

func TestAPCForbiddenContinuationAndLiterals(t *testing.T) {
	for _, src := range []string{
		"CALL FUNCTION 'X'\n DESTINATION 'NONE'.",
		"CALL FUNCTION 'X'\n STARTING NEW TASK 'T'.",
		"CALL FUNCTION 'X'\n IN BACKGROUND TASK.",
		"WAIT\n UP TO 1 SECONDS.",
		"SUBMIT\n zvsp_report_runner AND RETURN.",
		"COMMIT WORK\n AND WAIT.",
		"CALL\n TRANSACTION 'SE38'.",
		"LEAVE\n TO TRANSACTION 'SE38'.",
		"WAIT: UP TO 1 SECONDS.",
		"CALL: FUNCTION 'X' DESTINATION 'NONE'.",
		"LEAVE: TO TRANSACTION 'X'.",
		"WAIT UNTIL flag = 'X' UP TO 5 SECONDS.",
		"WAIT:\n UNTIL flag = abap_true.",
	} {
		if got := forbiddenAPCStatements(src); len(got) != 1 {
			t.Errorf("%q: got %v, want one forbidden statement", src, got)
		}
	}
	for _, src := range []string{
		"* SUBMIT forbidden.\nWRITE 'okay'.",
		"WRITE 'okay'. \" WAIT UP TO 1 SECONDS.",
		"WRITE 'CALL FUNCTION X DESTINATION NONE'.",
		"WRITE `SUBMIT X. WAIT UP TO 1 SECONDS`.",
		"CALL FUNCTION 'X' EXPORTING text = 'DESTINATION NONE'.",
		"DATA: lv_wait TYPE i, lv_until TYPE i.",
		"WRITE: 'WAIT: UP TO 1 SECONDS'.",
	} {
		if got := forbiddenAPCStatements(src); len(got) != 0 {
			t.Errorf("%q: unexpected forbidden statement %v", src, got)
		}
	}
}
