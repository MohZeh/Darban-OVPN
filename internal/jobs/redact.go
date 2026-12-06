package jobs

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// MaxLine is the most characters of a line of output kept; MaxOutput is the most lines.
const (
	MaxLine   = 200
	MaxOutput = 30
)

var (
	ansi      = regexp.MustCompile(`\x1b(\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)
	address   = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://\S*`)
	assigned  = regexp.MustCompile(`(?i)\b(token|secret|password|passphrase|key)(\s*[=:]\s*)\S+`)
	ageSecret = regexp.MustCompile(`AGE-SECRET-KEY-\S+`)
	longWord  = regexp.MustCompile(`[A-Za-z0-9_+/=-]{40,}`)
)

// Clean is a line of what a job printed, as it may be shown: without colours and control characters, without the
// address of a link or anything that looks like a token, and no longer than MaxLine. A link's address holds its
// token, so every address is hidden, not only the links of this tool; a word of 40 characters or more is one too
// (a link token is 64 hexadecimal digits). Empty when nothing is left of it.
func Clean(line string) string {
	line = strings.ToValidUTF8(line, "?")
	line = ansi.ReplaceAllString(line, "")
	line = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\r' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, line)
	line = address.ReplaceAllString(line, "[link]")
	line = ageSecret.ReplaceAllString(line, "[hidden]")
	line = assigned.ReplaceAllString(line, "${1}${2}[hidden]")
	line = longWord.ReplaceAllString(line, "[hidden]")
	line = strings.TrimSpace(line)
	if utf8.RuneCountInString(line) > MaxLine {
		runes := []rune(line)
		line = string(runes[:MaxLine-1]) + "…"
	}
	return line
}
