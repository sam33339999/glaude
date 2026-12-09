package sessionview

import (
	"strings"
	"testing"
)

func TestRenderMarkdown(t *testing.T) {
	contains := []struct{ src, want string }{
		{"**b**", "<strong>b</strong>"},
		{"```go\nx := 1\n```", "<pre><code"},
		{"| a | b |\n|---|---|\n| 1 | 2 |", "<table>"},
		{"~~x~~", "<del>x</del>"},
	}
	for _, c := range contains {
		if got := renderMarkdown(c.src); !strings.Contains(got, c.want) {
			t.Errorf("renderMarkdown(%q) = %q, want it to contain %q", c.src, got, c.want)
		}
	}
}

func TestRenderMarkdownDropsActiveContent(t *testing.T) {
	src := "[x](javascript:alert(1))\n\n<img src=x onerror=alert(1)>\n\n<script>alert(1)</script>\n\ninline <b onclick=\"x()\">b</b>"
	got := strings.ToLower(renderMarkdown(src))
	for _, bad := range []string{"javascript:", "onerror", "<script", "onclick", "<img"} {
		if strings.Contains(got, bad) {
			t.Errorf("output contains %q: %s", bad, got)
		}
	}
}

// The page's CSP forbids inline style attributes, which is how goldmark
// aligns table cells by default.
func TestRenderMarkdownTableAlignWithoutInlineStyle(t *testing.T) {
	got := renderMarkdown("| a | b |\n|:-:|--:|\n| 1 | 2 |")
	if strings.Contains(got, "style=") {
		t.Errorf("inline style in output: %s", got)
	}
	if !strings.Contains(got, `align="center"`) || !strings.Contains(got, `align="right"`) {
		t.Errorf("alignment lost: %s", got)
	}
}
