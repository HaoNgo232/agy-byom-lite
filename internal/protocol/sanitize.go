package protocol

import (
	"regexp"
	"strings"
)

var leakedToolMarkupRe = regexp.MustCompile(`<\|fim_[a-z_]+\|>|<parameter=|</function>|<function=`)

var paramClose = "</" + "parameter>"

var leakedToolMarkupStrip = []*regexp.Regexp{
	regexp.MustCompile(`<\|fim_[a-z_]+\|>`),
	regexp.MustCompile(`<parameter=[^>]*>[\s\S]*?` + paramClose),
	regexp.MustCompile(`<parameter=[^>]*>`),
	regexp.MustCompile(paramClose),
	regexp.MustCompile(`</?function[^>]*>`),
	regexp.MustCompile(`</?tool_call[^>]*>`),
}

func stripLeakedToolMarkup(text string) string {
	for _, re := range leakedToolMarkupStrip {
		text = re.ReplaceAllString(text, "")
	}
	return strings.TrimSpace(text)
}
