<!-- moorline:begin -->
## moorline

This repo has a code map. `moor` reads it from the code and git history, so it is never out of date. Use it before you search by hand.

- **Start of a task:** `moor context "<the request in plain words>"` gives the files, symbols and project notes that matter.
- **Read less:** `moor show <Symbol>` or `moor show <path>#<Symbol>` prints one definition and who uses it.
- **Before you change a signature or delete something:** `moor impact <Symbol>` lists callers and the tests to run.
- **Before you say you are done:** `moor check` finds broken project rules, callers you missed, copied code, and notes your change made untrue. Fix every `error`, and deal with each `warn` or say why not.
- **When other branches may be in play:** `moor peers` shows who else is changing the same code.

Notes marked UNCHECKED or STALE may be wrong: trust the code, then fix the note.

When you learn something the code cannot say (why a choice was made, a rule the owner stated, a trap that cost time), save it. Do not write notes that only describe what code does.

```
moor note add --type decision --title "Refunds are async" --anchor src/refund.ts#refund --body "Why: ..."
```

If moorline's MCP tools are available, use them instead of the commands. They do the same.
<!-- moorline:end -->
