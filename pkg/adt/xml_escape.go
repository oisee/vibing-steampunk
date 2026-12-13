package adt

import "strings"

// xmlEscaper escapes the five XML special characters and the whitespace
// that attribute normalisation would otherwise turn into spaces. It is safe for both
// element text and attribute values (double- or single-quoted).
var xmlEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&quot;",
	"'", "&apos;",
	// A raw newline or tab in an attribute is normalised to a space by the
	// XML parser; as a character reference it survives.
	"\n", "&#xA;",
	"\r", "&#xD;",
	"\t", "&#x9;",
)

// escapeXML is the one helper every request body in this package uses for a
// value that comes from a caller (names, packages, URIs, descriptions). A
// body built with Sprintf from an unescaped value lets a crafted name close
// the attribute and add elements of its own, such as a second
// objectReference in an activation request.
func escapeXML(s string) string {
	return xmlEscaper.Replace(s)
}
