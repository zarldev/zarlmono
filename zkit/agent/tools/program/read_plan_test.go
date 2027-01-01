package program_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

func TestLiteralReads(t *testing.T) {
	const batch = `call_many([
		{"name": "read", "args": {"path": "a", "limit": 0}},
		{"args": {"path": "b", "offset": 12}, "name": "read"},
	])`
	batchArgs := []tools.ToolParameters{{"path": "a", "limit": int64(0)}, {"path": "b", "offset": int64(12)}}
	for _, tc := range []struct {
		name   string
		script string
		want   []tools.ToolParameters
	}{
		{
			name:   "single read",
			script: `emit(call("read", {"path":"a"}))`,
			want:   []tools.ToolParameters{{"path": "a"}},
		},
		{
			name:   "decoded arguments stay in runtime types without defaults",
			script: `emit(call("r\x65ad", {"path": "a\x2fb/界", "offset": -2, "limit": 0x10, "hash_len": 3}))`,
			want:   []tools.ToolParameters{{"path": "a/b/界", "offset": int64(-2), "limit": int64(16), "hash_len": int64(3)}},
		},
		{
			name:   "direct batch",
			script: `emit(` + batch + `)`,
			want:   batchArgs,
		},
		{
			name:   "batch local with comment",
			script: `rs = ` + batch + "\nemit(rs) # done\n",
			want:   batchArgs,
		},
		{
			name:   "alias and projected fields do not change request order",
			script: `rs = ` + batch + "\nfirst = rs[0]\ncontent = first['data']\nemit([rs[1]['error'], content])",
			want:   batchArgs,
		},
		{
			name:   "inline projection still includes the whole batch",
			script: `emit((` + batch + `)[1]["data"])`,
			want:   batchArgs,
		},
		{
			name:   "single result projection",
			script: `r = call('read', {'path': r'a\b'}); emit(r['ok'])`,
			want:   []tools.ToolParameters{{"path": `a\b`}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := program.LiteralReads(tc.script)
			if !ok || len(got) != len(tc.want) {
				t.Fatalf("LiteralReads(%q) = (%#v, %t), want %d reads", tc.script, got, ok, len(tc.want))
			}
			for i, req := range got {
				if req.ToolName != code.ToolNameRead || !maps.Equal(req.Arguments, tc.want[i]) {
					t.Errorf("read %d = %q %#v, want %q %#v", i, req.ToolName, req.Arguments, code.ToolNameRead, tc.want[i])
				}
			}
		})
	}
}

func TestLiteralReadsRejectsUnprovenPrograms(t *testing.T) {
	const (
		read = `call("read", {"path": "a"})`
		emit = `emit(` + read + `)`
		item = `{"name":"read", "args":{"path":"a"}}`
	)
	for _, tc := range []struct {
		name   string
		script string
	}{
		{name: "empty", script: "# no requests"},
		{name: "no emit", script: `r = ` + read},
		{name: "missing delimiter", script: emit[:len(emit)-1]},
		{name: "other tool", script: `emit(call("grep", {"path": "a"}))`},
		{name: "mixed batch", script: `emit(call_many([` + item + `, {"name":"edit", "args":{"path":"b"}}]))`},
		{name: "empty batch", script: `emit(call_many([]))`},
		{name: "non-list batch", script: `emit(call_many((` + item + `,)))`},
		{name: "missing batch args", script: `emit(call_many([{"name":"read", "other":{"path":"a"}}]))`},
		{name: "extra batch keys", script: `emit(call_many([{"name":"read", "args":{"path":"a"}, "extra":0}]))`},
		{name: "duplicate batch key", script: `emit(call_many([{"name":"edit", "name":"read", "args":{"path":"a"}}]))`},
		{name: "tuple indexing", script: `emit((` + read + `,)[0])`},
		{name: "hidden call in overwritten argument", script: `emit(call("read", {"path": call("edit", {}), "pa\x74h":"a"}))`},
		{name: "hidden call in argument", script: `emit(call("read", {"path":"a", "offset": call("edit", {})}))`},
		{name: "hidden call in list", script: `r = ` + read + `; emit([r, r[bash("pwd")]])`},
		{name: "dynamic builtin", script: "f = call\nemit(f(\"read\", {\"path\":\"a\"}))"},
		{name: "dynamic tool name", script: `emit(call("re" + "ad", {"path":"a"}))`},
		{name: "dynamic path", script: `emit(call("read", {"path":"a" + "b"}))`},
		{name: "direct names are not supported", script: `emit(read({"path":"a"}))`},
		{name: "indirect emit", script: `emit(*[` + read + `])`},
		{name: "keyword arguments outside subset", script: `emit(call(name="read", args={"path":"a"}))`},
		{name: "extra argument", script: `emit(call("read", {"path":"a"}, {}))`},
		{name: "missing path", script: `emit(call("read", {"offset":0}))`},
		{name: "non-dict args", script: `emit(call("read", None))`},
		{name: "numeric path", script: `emit(call("read", {"path":10}))`},
		{name: "empty path", script: `emit(call("read", {"path":""}))`},
		{name: "non-UTF8 path", script: `emit(call("read", {"path":"\xff"}))`},
		{name: "NUL path", script: `emit(call("read", {"path":"a\x00b"}))`},
		{name: "bytes path", script: `emit(call("read", {"path":b"a"}))`},
		{name: "bytes tool name", script: `emit(call(b"read", {"path":"a"}))`},
		{name: "non-string key", script: `emit(call("read", {"path":"a", 1:2}))`},
		{name: "duplicate key", script: `emit(call("read", {"path":"a", "path":"b"}))`},
		{name: "limit is not an integer", script: `emit(call("read", {"path":"a", "limit":2.5}))`},
		{name: "limit overflows int64", script: `emit(call("read", {"path":"a", "limit":99999999999999999999}))`},
		{name: "invalid hash length", script: `emit(call("read", {"path":"a", "hash_len":5}))`},
		{name: "unknown read argument", script: `emit(call("read", {"path":"a", "extra":true}))`},
		{name: "shadowed call", script: `call = ` + read + "; " + emit},
		{name: "shadowed emit", script: `emit = ` + read + "; emit(emit)"},
		{name: "shadowed universe name", script: `len = ` + read + "; emit(len)"},
		{name: "local reassignment", script: `r = ` + read + "; r = r; emit(r)"},
		{name: "local mutation", script: `r = ` + read + `; r["data"] = r; emit(r)`},
		{name: "undefined local", script: `r = ` + read + `; emit(other)`},
		{name: "missing result field", script: `emit(` + read + `["unknown"])`},
		{name: "unknown data shape", script: `emit(` + read + `["data"][0])`},
		{name: "out-of-range batch projection", script: `emit(call_many([` + item + `])[1])`},
		{name: "arbitrary comprehension", script: `rs = call_many([` + item + `]); emit([r['data'] for r in rs])`},
		{name: "trailing effect", script: emit + `; call("edit", {})`},
		{name: "trailing read", script: emit + "; " + read},
		{name: "trailing assignment", script: emit + "; r = " + read},
		{name: "multiple emits", script: emit + "; " + emit},
		{name: "multiple request sites", script: `r = ` + read + "; " + emit},
		{name: "branch", script: "if True:\n    " + emit},
		{name: "load", script: `load("a", "fn"); ` + emit},
		{name: "oversized script", script: emit + " # " + strings.Repeat("x", 32<<10)},
		{name: "oversized batch", script: `emit(call_many([` + strings.Repeat(item+",", 21) + `]))`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := program.LiteralReads(tc.script); ok || got != nil {
				t.Errorf("LiteralReads(%q) = (%#v, %t), want (nil, false)", tc.script, got, ok)
			}
		})
	}
}
