package embedded

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// ZCL_VSP_TADIR_MOVE runs in the APC session. It commits the move with a
// plain COMMIT WORK: COMMIT WORK AND WAIT and WAIT dump there
// (APC_ILLEGAL_STATEMENT), and the dump rolls the move back without an
// answer. SET UPDATE TASK LOCAL is ruled out with them, so the commit stays
// the one statement that decides how the move is written.
var tadirMoveForbidden = []*regexp.Regexp{
	regexp.MustCompile(`^COMMIT\s+WORK\s+AND\s+WAIT\b`),
	regexp.MustCompile(`^WAIT\b`),
	regexp.MustCompile(`^SET\s+UPDATE\s+TASK\s+LOCAL\b`),
}

func forbiddenTadirMoveStatements(src string) []string {
	var bad []string
	for _, statement := range abapStatements(src) {
		masked := maskAPCLiterals(statement)
		for _, pattern := range tadirMoveForbidden {
			if pattern.MatchString(masked) {
				bad = append(bad, statement)
				break
			}
		}
	}
	return bad
}

func TestTadirMoveCommitsWithoutWait(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "src", "zcl_vsp_tadir_move.clas.abap"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, statement := range forbiddenTadirMoveStatements(src) {
		t.Errorf("ZCL_VSP_TADIR_MOVE: %q dumps or changes the commit in the APC session", statement)
	}
	commits := 0
	for _, statement := range abapStatements(src) {
		if regexp.MustCompile(`^COMMIT\s+WORK\s*\.?$`).MatchString(maskAPCLiterals(statement)) {
			commits++
		}
	}
	if commits != 1 {
		t.Errorf("ZCL_VSP_TADIR_MOVE: %d plain COMMIT WORK statements, want exactly 1 (the move is not written without it)", commits)
	}
}

func TestTadirMoveGuardCatchesEachForm(t *testing.T) {
	for _, src := range []string{
		"COMMIT WORK AND WAIT.",
		"COMMIT WORK\n AND WAIT.",
		"WAIT UP TO 1 SECONDS.",
		"WAIT: UP TO 1 SECONDS.",
		"SET UPDATE TASK LOCAL.",
		"set update task\n local.",
	} {
		if got := forbiddenTadirMoveStatements(src); len(got) != 1 {
			t.Errorf("%q: got %v, want one forbidden statement", src, got)
		}
	}
	for _, src := range []string{"COMMIT WORK.", "rv_msg = 'WAIT'.", "\" COMMIT WORK AND WAIT is forbidden"} {
		if got := forbiddenTadirMoveStatements(src); len(got) != 0 {
			t.Errorf("%q: got %v, want none", src, got)
		}
	}
}
