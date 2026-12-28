<!-- moorline:begin -->
## moorline

This repo has a code map. `moor` reads it from the code and git history, so it is never out of date. Use it before you search by hand.

- **Start of a task:** `moor context "<the request in plain words>"` gives the files, symbols and project notes that matter.
- **Before you build a feature:** `moor plan "<what to build>"` lists the corner cases to settle, from the code you will touch and the bugs fixed there before.
- **Read the code a task is about:** `moor read "<what you need to understand>"` prints the functions that matter in full and names what is around them. Use it before opening whole files. It does not repeat code you were already given; add `--fresh` if you cannot see that code (as a subagent, always).
- **Learn what a folder is for:** `moor area <folder>`.
- **Read one definition:** `moor show <Symbol>` or `moor show <path>#<Symbol>` prints one definition and who uses it.
- **Before you change a signature or delete something:** `moor impact <Symbol>` lists callers and the tests to run.
- **Before you say you are done:** `moor check` finds checks and error handling that your change removed, limits and conditions it flipped, callers and values it missed, secrets, broken project rules, and notes it made untrue. Fix every `error`, and deal with each `warn` or say why not.
- **To review a change:** `moor review` (or `moor review <branch>`, `moor review --pr <number>`) rates its risk and says where to look and what to ask. Add `--pack` for the changed code itself, with callers, tests and past lessons.
- **When other branches may be in play:** `moor peers` shows who else is changing the same code.

If a finding is wrong, say why in a comment with `moor:ignore` on that line. It silences warnings only: errors, secrets and project rules stay. Do not use it to get past a real problem.

Notes marked UNCHECKED or STALE may be wrong: trust the code, then fix the note.

When you learn something the code cannot say (why a choice was made, a rule the owner stated, a trap that cost time, the cause of a bug you fixed), save it. Use `--type lesson` for a bug that could come back. Do not write notes that only describe what code does.

```
moor note add --type decision --title "Refunds are async" --anchor src/refund.ts#refund --body "Why: ..."
```

If moorline's MCP tools are available, use them instead of the commands. They do the same.
<!-- moorline:end -->
