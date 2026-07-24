package sdk

import (
	"regexp"
)

// (label, pattern). Order matters: more specific patterns run first.
var redactPatterns = []struct {
	label string
	re    *regexp.Regexp
}{
	{"EMAIL", regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)},
	{"SSN", regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`)},
	{"CREDIT_CARD", regexp.MustCompile(`\b(?:\d[ \-]?){13,16}\b`)},
	{"PHONE", regexp.MustCompile(`\b(?:\+?\d{1,3}[ \-]?)?(?:\(?\d{3}\)?[ \-]?)\d{3}[ \-]?\d{4}\b`)},
}

// Redact masks common PII. Runs before anything is shipped, so raw emails,
// cards, etc. are never persisted.
func Redact(text string) string {
	if text == "" {
		return text
	}
	out := text
	for _, p := range redactPatterns {
		out = p.re.ReplaceAllString(out, "[REDACTED_"+p.label+"]")
	}
	return out
}
