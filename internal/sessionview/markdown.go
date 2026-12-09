package sessionview

import (
	"bytes"
	"html"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

// md renders with goldmark's safe defaults: raw HTML in the source is
// dropped and dangerous link targets (javascript:, data: …) are emptied.
// html.WithUnsafe must never be enabled — the page inserts this output as
// HTML, and the source is model output.
//
// Table cells are aligned with the align attribute: goldmark's default is an
// inline style, which the page's Content-Security-Policy blocks.
var md = goldmark.New(goldmark.WithExtensions(
	extension.Linkify,
	extension.NewTable(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute)),
	extension.Strikethrough,
	extension.TaskList,
))

// renderMarkdown converts assistant text to HTML. If conversion fails the
// text comes back escaped in a <pre>, never raw.
func renderMarkdown(src string) string {
	var buf bytes.Buffer
	if err := md.Convert([]byte(src), &buf); err != nil {
		return "<pre>" + html.EscapeString(src) + "</pre>"
	}
	return buf.String()
}
