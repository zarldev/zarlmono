# Code Mode: narrow results and recover output

Use `program` for a group of related lookups. Read results are anchored text;
grep results are structured. Check `ok` before using `data`, and use raw
strings for regexes. This batch returns one narrow read and up to three
match locations in input order, not whole matching lines.

```starlark
text, matches = call_many([
    {'name':'read', 'args':{'path':'internal/server.go', 'offset':1, 'limit':2}},
    {'name':'grep', 'args':{'pattern':r'\bHandler\b', 'path':'internal', 'max_results':3}},
])
emit([
    'internal/server.go\n' + text['data'] if text['ok'] else text['error'],
    {'locations': [[h['file'], h['line']] for h in (matches['data']['Hits'] or [])],
     'truncated': matches['data']['Truncated']} if matches['ok'] else matches['error'],
])
```

If the host issued an overflow receipt, call **`program_output_read` directly**
with the actual receipt, not from within Starlark. Start at offset zero:

```json
{"receipt":"<issued receipt>","offset":0,"limit":4096}
```

Append `content` in order. Use each page's `next_offset` until `done`, then
decode the joined JSON. A page is not necessarily valid JSON by itself.
Do not rerun work to recover it. Without a receipt there is no page to read;
limit the emitted fields instead. A child that ran before a script error
does not thereby have an output receipt.
