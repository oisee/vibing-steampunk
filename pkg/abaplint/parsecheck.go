package abaplint

// The fast local parse check: what the lexer, the statement splitter and the
// statement matcher can say about a source without a system. It is a gate
// for imports, so each kind of problem must be one that valid ABAP never
// produces here:
//
//   - a statement the matcher leaves "Unknown". The matcher's last fallback
//     (Move) takes any statement today, so this stays empty until the
//     matcher is made strict; it is kept so that change shows up here.
//   - a source that ends inside a statement (no closing period).
//   - a statement whose parentheses or brackets do not balance.
//
// Measured on abapGit (standalone, 165k lines, and the developer edition's
// src/, 786 files) and on ZADT_VSP's src/: none of the three kinds occurs.

// Kinds of ParseProblem.
const (
	ProblemUnknown      = "unknown statement"
	ProblemUnterminated = "no closing period"
	ProblemUnbalanced   = "unbalanced parentheses"
)

// ParseProblem is a statement the fast parse check could not take.
type ParseProblem struct {
	Row  int // 1-based row of the statement's first token
	Kind string
	Text string // the statement's tokens, shortened
}

// ParseCheck lexes, splits and classifies source and returns its parse
// problems, and the number of statements (comments and empty ones not
// counted).
func ParseCheck(source string) (problems []ParseProblem, statements int) {
	stmts := NewABAPFile("", source).GetStatements()
	last := -1
	for i, st := range stmts {
		switch st.Type {
		case "Comment", "Empty":
			continue
		}
		statements++
		last = i
		if st.Type == "Unknown" {
			problems = append(problems, newParseProblem(st, ProblemUnknown))
			continue
		}
		if st.Type != "NativeSQL" && !parensBalance(st.Tokens) {
			problems = append(problems, newParseProblem(st, ProblemUnbalanced))
		}
	}
	if last >= 0 {
		st := stmts[last]
		if n := len(st.Tokens); n > 0 && st.Tokens[n-1].Str != "." {
			problems = append(problems, newParseProblem(st, ProblemUnterminated))
		}
	}
	return problems, statements
}

func newParseProblem(st Statement, kind string) ParseProblem {
	p := ParseProblem{Kind: kind, Text: st.ConcatTokens()}
	if len(st.Tokens) > 0 {
		p.Row = st.Tokens[0].Row
	}
	if r := []rune(p.Text); len(r) > 60 {
		p.Text = string(r[:57]) + "..."
	}
	return p
}

func parensBalance(tokens []Token) bool {
	depth := 0
	for _, t := range tokens {
		switch t.Type {
		case TokenParenLeft, TokenParenLeftW, TokenWParenLeft, TokenWParenLeftW,
			TokenBracketLeft, TokenBracketLeftW, TokenWBracketLeft, TokenWBracketLeftW:
			depth++
		case TokenParenRight, TokenParenRightW, TokenWParenRight, TokenWParenRightW,
			TokenBracketRight, TokenBracketRightW, TokenWBracketRight, TokenWBracketRightW:
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}
