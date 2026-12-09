package sessionview

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tunsuy/glaude/pkg/types"
)

// msgs builds msgLines from (role, blocksJSON) pairs; line numbers are 0,1,2…
func mkMsgs(t *testing.T, pairs ...string) []msgLine {
	t.Helper()
	var out []msgLine
	for i := 0; i < len(pairs); i += 2 {
		var blocks []types.ContentBlock
		if err := json.Unmarshal([]byte(pairs[i+1]), &blocks); err != nil {
			t.Fatalf("blocks %d: %v", i/2, err)
		}
		out = append(out, msgLine{N: i / 2, Time: time.Unix(int64(1000+i), 0).UTC(),
			Msg: types.Message{Role: types.Role(pairs[i]), Content: blocks}})
	}
	return out
}

func toolUse(id, name, input string) string {
	return `{"type":"tool_use","id":"` + id + `","name":"` + name + `","input":` + input + `}`
}

func toolResult(t *testing.T, id, text string, isErr bool) string {
	return mustJSON(t, map[string]any{"type": "tool_result", "tool_use_id": id, "is_error": isErr,
		"content": []any{map[string]any{"type": "text", "text": text}}})
}

func firstTool(t *testing.T, it Item) *ToolCall {
	t.Helper()
	for _, b := range it.Blocks {
		if b.Kind == "tool" {
			return b.Tool
		}
	}
	t.Fatalf("no tool block in %+v", it)
	return nil
}

func TestPairToolUseWithResult(t *testing.T) {
	items := buildItems(mkMsgs(t,
		"assistant", "["+textBlock(t, "看一下")+","+toolUse("t1", "Bash", `{"command":"ls"}`)+"]",
		"user", "["+toolResult(t, "t1", "a\nb", false)+"]",
	))
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1 (tool-result-only user message folds away)", len(items))
	}
	if items[0].Kind != "assistant" || !items[0].Time.Equal(time.Unix(1000, 0)) {
		t.Errorf("item = %+v", items[0])
	}
	tc := firstTool(t, items[0])
	if tc.ID != "t1" || tc.Name != "Bash" || tc.Summary != "ls" || !tc.HasResult || tc.IsError {
		t.Errorf("tool = %+v", tc)
	}
	if string(tc.Input) != `{"command":"ls"}` {
		t.Errorf("input = %s", tc.Input)
	}
	if len(tc.Result) != 1 || tc.Result[0].Kind != "text" || tc.Result[0].Text != "a\nb" {
		t.Errorf("result = %+v", tc.Result)
	}
}

func TestPairErrorResult(t *testing.T) {
	items := buildItems(mkMsgs(t,
		"assistant", "["+toolUse("t1", "Bash", `{"command":"x"}`)+"]",
		"user", "["+toolResult(t, "t1", "boom", true)+"]",
	))
	if tc := firstTool(t, items[0]); !tc.HasResult || !tc.IsError {
		t.Errorf("tool = %+v", tc)
	}
}

func TestToolUseWithoutResult(t *testing.T) {
	items := buildItems(mkMsgs(t, "assistant", "["+toolUse("t1", "Bash", `{"command":"x"}`)+"]"))
	if tc := firstTool(t, items[0]); tc.HasResult || len(tc.Result) != 0 {
		t.Errorf("tool = %+v", tc)
	}
}

func TestOrphanToolResultKept(t *testing.T) {
	items := buildItems(mkMsgs(t, "user", "["+toolResult(t, "gone", "out", false)+"]"))
	if len(items) != 1 {
		t.Fatalf("items = %d", len(items))
	}
	tc := firstTool(t, items[0])
	if tc.Name != "(unknown)" || tc.ID != "gone" || !tc.HasResult || tc.Result[0].Text != "out" {
		t.Errorf("tool = %+v", tc)
	}
}

func TestUserMessageKeepsTextBesideToolResult(t *testing.T) {
	items := buildItems(mkMsgs(t,
		"assistant", "["+toolUse("t1", "Bash", `{"command":"x"}`)+"]",
		"user", "["+toolResult(t, "t1", "ok", false)+","+textBlock(t, "繼續")+"]",
	))
	if len(items) != 2 || items[1].Kind != "user" {
		t.Fatalf("items = %+v", items)
	}
	if len(items[1].Blocks) != 1 || items[1].Blocks[0].Text != "繼續" {
		t.Errorf("user blocks = %+v", items[1].Blocks)
	}
}

func TestInjectedUserIsSystem(t *testing.T) {
	items := buildItems(mkMsgs(t,
		"user", "["+textBlock(t, `  <task-notification id="a1" status="completed">x</task-notification>`)+"]",
		"user", "["+textBlock(t, "a < b")+"]",
	))
	if items[0].Kind != "system" || items[1].Kind != "user" {
		t.Errorf("kinds = %s, %s; want system, user", items[0].Kind, items[1].Kind)
	}
}

func TestImageStripped(t *testing.T) {
	data := base64.StdEncoding.EncodeToString([]byte{1, 2, 3})
	img := `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + data + `"}}`
	nested := `{"type":"tool_result","tool_use_id":"t1","content":[` + img + `]}`
	items := buildItems(mkMsgs(t,
		"user", "["+textBlock(t, "看圖")+","+img+"]",
		"assistant", "["+toolUse("t1", "Read", `{"file_path":"/a.png"}`)+"]",
		"user", "["+textBlock(t, "x")+","+nested+"]",
	))
	top := items[0].Blocks[1]
	if top.Kind != "image" || top.Image == nil {
		t.Fatalf("block = %+v", top)
	}
	if *top.Image != (ImageRef{Line: 0, Path: "1", MediaType: "image/png", Bytes: 3}) {
		t.Errorf("image = %+v", *top.Image)
	}
	res := firstTool(t, items[1]).Result
	if len(res) != 1 || res[0].Image == nil || *res[0].Image != (ImageRef{Line: 2, Path: "1.0", MediaType: "image/png", Bytes: 3}) {
		t.Errorf("nested = %+v", res)
	}
	if out := mustJSON(t, items); strings.Contains(out, data) {
		t.Error("base64 image data leaked into the output")
	}
}

func TestImageURLBecomesText(t *testing.T) {
	items := buildItems(mkMsgs(t, "user", `[{"type":"image","source":{"type":"url","url":"https://e.x/a.png"}}]`))
	b := items[0].Blocks[0]
	if b.Kind != "text" || !strings.Contains(b.Text, "https://e.x/a.png") {
		t.Errorf("block = %+v", b)
	}
}

func TestOnlyAssistantTextBecomesHTML(t *testing.T) {
	const evil = "<script>alert(1)</script>"
	items := buildItems(mkMsgs(t,
		"user", "["+textBlock(t, "hi "+evil)+"]",
		"assistant", `[{"type":"thinking","thinking":"`+evil+`"},`+textBlock(t, "**好** "+evil)+","+toolUse("t1", "Bash", `{"command":"x"}`)+"]",
		"user", "["+toolResult(t, "t1", evil, false)+"]",
	))
	var walk func(bs []Block, assistant bool)
	sawHTML := false
	walk = func(bs []Block, assistant bool) {
		for _, b := range bs {
			if b.HTML != "" {
				if !assistant || b.Kind != "text" {
					t.Errorf("HTML on a %s block of a non-assistant-text source: %q", b.Kind, b.HTML)
				}
				if strings.Contains(strings.ToLower(b.HTML), "<script") {
					t.Errorf("script tag survived: %q", b.HTML)
				}
				sawHTML = true
			}
			if b.Tool != nil {
				walk(b.Tool.Result, false)
			}
		}
	}
	for _, it := range items {
		walk(it.Blocks, it.Kind == "assistant")
	}
	if !sawHTML {
		t.Error("assistant text was not rendered to HTML")
	}
	if items[1].Blocks[0].Kind != "thinking" || items[1].Blocks[0].Text != evil {
		t.Errorf("thinking = %+v", items[1].Blocks[0])
	}
	if !strings.Contains(items[1].Blocks[1].Text, evil) {
		t.Error("assistant text block must keep the raw text too")
	}
}

func TestToolSummary(t *testing.T) {
	long := strings.Repeat("中", 200)
	cases := []struct {
		name  string
		input map[string]any
		want  string
	}{
		{"Bash", map[string]any{"command": "a\nb"}, "a b"},
		{"Read", map[string]any{"file_path": "/x", "limit": 3.0}, "/x"},
		{"Foo", map[string]any{"n": 1.0}, `{"n":1}`},
		{"Foo", nil, ""},
		{"Agent", map[string]any{"prompt": "p", "description": "d"}, "d"},
	}
	for _, c := range cases {
		if got := toolSummary(c.name, c.input); got != c.want {
			t.Errorf("%s %v: got %q, want %q", c.name, c.input, got, c.want)
		}
	}
	got := toolSummary("Bash", map[string]any{"command": long})
	if n := utf8.RuneCountInString(got); n != 121 || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
		t.Errorf("long summary: %d runes, valid=%v", n, utf8.ValidString(got))
	}
}
