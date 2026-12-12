# moorline

moorline gives AI coding agents a map of your code, and notes that know when they have gone out of date.

Agents waste most of their reading on finding the right place, and they break rules that are written down nowhere. The usual fix is a big `CLAUDE.md` or a hand-kept knowledge base. Both rot: the code changes, the notes do not, and the agent trusts them anyway.

moorline splits the problem in two:

- **What the code can say, moorline reads itself.** Files, symbols, callers, tests, which files change together, and the words your commits use for each file. There is nothing to write and nothing to keep up to date.
- **What the code cannot say, you write as a note, moored to the code it is about.** Each note carries a fingerprint of that code. When the code changes, the note is marked, and the agent is told not to rely on it until someone confirms it.

It is one binary of about 3.5 MB with no dependencies, no server, no database and no API key. Your code never leaves your machine.

```console
$ moor check
error src/flask/sansio/blueprints.py:274: No print in library code (rule no-print-in-library-code)
warn  src/flask/sansio/blueprints.py:273: the signature of Blueprint.register changed. Not updated: src/flask/sansio/app.py#App.register_blueprint
warn  src/flask/sansio/blueprints.py: note "Blueprints may register more than once" describes src/flask/sansio/blueprints.py#Blueprint.register (signature changed). If it is still true, run: moor note verify blueprints-may-register-more-than-once. If not, edit it.
```

## Quick start

You need git. Install `moor` in one of two ways.

**With Go** (1.22 or later):

```sh
go install github.com/subbumachunuru/moorline/cmd/moor@latest
```

If `moor` is not found afterwards, add `$(go env GOPATH)/bin` to your `PATH`.

**Without Go**, on macOS or Linux, download the latest [release](https://github.com/subbumachunuru/moorline/releases/latest):

```sh
os=$(uname -s | tr A-Z a-z); arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fL "https://github.com/subbumachunuru/moorline/releases/latest/download/moor-$os-$arch.tar.gz" | tar -xz
mkdir -p ~/.local/bin && mv moor ~/.local/bin/
```

If `moor` is not found afterwards, add `~/.local/bin` to your `PATH`. On Windows, download `moor-windows-amd64.tar.gz` (or `arm64`), unpack it, and put `moor.exe` in a folder on your `PATH`. Each release has a `SHA256SUMS` file to check downloads against.

The binaries are not signed by Apple, so macOS may block one that you download in a browser. The commands above avoid that.

Then set up your repo:

```sh
cd your-repo
moor init
```

`moor init` connects the agents it finds in the repo and prints an overview. To choose agents yourself, run `moor install claude`, `cursor`, `gemini`, `copilot`, `agents` (anything that reads `AGENTS.md`) or `all`. Restart your agent afterwards.

| Agent | Instructions | MCP tools | Hooks |
| --- | --- | --- | --- |
| Claude Code | `CLAUDE.md` | `.mcp.json` | yes |
| Cursor | `AGENTS.md` | `.cursor/mcp.json` | no |
| Gemini CLI | `GEMINI.md` | `.gemini/settings.json` | no |
| GitHub Copilot | `.github/copilot-instructions.md` | `.vscode/mcp.json` | no |
| Codex and others | `AGENTS.md` | `codex mcp add moorline -- moor mcp` | no |

Your own text and settings in those files stay as they are, and `moor uninstall` takes out only what moorline added.

## What it does

```mermaid
flowchart LR
    Code["Your code"] --> Map
    Log["git history"] --> Map
    Map["Code map<br/>(cached in .git)"] --> C["context, impact, show"]
    Notes["Notes in .moor/<br/>with fingerprints"] --> C
    Map --> K["check, peers"]
    Notes --> K
    C --> Agent["AI agent<br/>(hooks, MCP or CLI)"]
    K --> Agent
```

### Find the right place

`moor context "<request>"` takes the request in plain words and returns the files, symbols, tests and notes that matter, within a token budget.

```console
$ moor context --budget 400 "binding fails for nested form slices in multipart upload"
Code most likely involved, best first:
context.go  (matches multipart, upload, form; past commits use these words)
  L722-725 func (c *Context) MultipartForm() (*multipart.Form, error)
  ...
binding/form_mapping.go  (matches form, slices, multipart; past commits use these words)
  L245-321 func setByForm(value reflect.Value, field reflect.StructField, ...
  tests: binding/form_mapping_test.go, binding/form_mapping_benchmark_test.go
```

`moor show <Symbol>` prints one definition with its callers and notes, so nobody has to open a 1,600-line file for 20 lines.

### See what a change reaches

`moor impact <Symbol>` lists callers, the tests to run, and files that usually change too. Links that were guessed from a method name are marked as likely, and when no caller is certain it says so and lists the places to check.

### Finish the change

`moor check` compares your work with the main branch and reports:

- lines that break a project rule, and files a rule says must change together,
- callers of a changed or removed function that were not updated,
- new functions that closely repeat an existing one, even when renamed,
- notes that your change may have made untrue,
- files that nearly always change with the ones you touched.

It exits with 1 when an `error` rule is broken, so it also works in CI.

### Work in parallel

`moor peers` compares your branch, symbol by symbol, with every unmerged branch and worktree. Nobody has to announce what they are doing, because the diffs already say it.

| Label | Meaning |
| --- | --- |
| `SAME CODE` | you both changed the same function, with different results |
| `THEY CHANGE WHAT YOU USE` | they changed or removed something your new code calls |
| `YOU CHANGE WHAT THEY USE` | the reverse |
| `MAYBE THE SAME JOB` | you both added something with the same name |

It sees other machines' branches once you run `git fetch`.

### Keep what the code cannot say

```sh
moor note add --type decision --title "Refunds are async" \
  --anchor src/refund.ts#refund --term chargeback \
  --body "The bank API takes up to 40s, so refund() only queues the job."

moor note add --type rule --title "Use the logger, not console" \
  --scope 'src/**/*.ts' --forbid 'console\.log' --severity error
```

A note is a Markdown file in `.moor/notes/`, so it is reviewed and merged like code:

```
---
type: decision
title: Refunds are async
anchor: src/refund.ts#refund sig=04f30a936a body=b51e0f067b
terms: chargeback
---

The bank API takes up to 40s, so refund() only queues the job.
```

| The code it is about | The note becomes |
| --- | --- |
| was reformatted, or its comments changed | still fresh |
| changed inside, with the same signature | unchecked: confirm it first |
| has a new signature, or is gone | stale: do not rely on it |
| moved to another file unchanged | moved: `moor note verify` follows it |

Rules can use `scope` (which paths), `forbid` (a regular expression for added lines), `require` (a file that must change too), `on: bugfix` or `on: always` (when to show it), and `severity: error`. Old code is never reported, only lines you add.

### With Claude Code, it happens by itself

Hooks add context to each request, speak up after an edit only when there is something new to say, and hold the agent back at the end once if an `error` rule is broken. Nothing is repeated within a session, edits are never blocked, and the hooks do nothing for a teammate who has not installed moorline.

## Does it work?

Every repo carries its own answer key: past commits. `moor eval` takes each commit message as the question and the code that commit changed as the answer. The map is rebuilt from the commit before, so it cannot look ahead. Run it on your own repo and see.

Share of the right files in the top five, over up to 100 recent commits per repo:

| Repo | Keyword count (like grep) | + word weights | + commit history | + code graph (`moor context`) |
| --- | --- | --- | --- | --- |
| cobra (Go) | 76% | 81% | 88% | **89%** |
| express (JS) | 75% | 81% | 82% | **83%** |
| requests (Python) | 77% | 83% | 87% | **88%** |
| zod (TypeScript) | 64% | 70% | 81% | **82%** |
| flask (Python) * | 76% | 78% | 76% | **79%** |
| gin (Go) * | 82% | 84% | **87%** | 86% |
| ripgrep (Rust) * | 56% | 75% | 81% | **84%** |
| okhttp (Kotlin) * | 47% | 58% | 66% | **67%** |

\* The ranking weights were tuned on these four. The first four were held out.

What this does and does not show:

- Commit history helps most. The code graph adds only a point or two to ranking. Its real job is `impact`, `check` and `peers`.
- Commit messages are written after the work, by people who know the code. Real requests are vaguer, so expect lower numbers.
- It measures finding files. Whether agents then finish more tasks, or cost less, has **not** been measured yet.

Speed, on okhttp (800 files, 146,000 lines) on a MacBook Air: 0.7 s for the first run and 0.4 s after that. On flask, the hook that runs on each prompt takes about 0.04 s.

## Limits

- **Languages.** Go, JavaScript, TypeScript, Python, Java, Kotlin, C# and Rust are read symbol by symbol. Other text files are searched by their words only.
- **Callers are read from source, not from a compiler.** Reflection, dependency injection, config and heavily dynamic code are invisible. moorline prefers to miss a link rather than invent one, so treat an empty list as "none found", not "none exist".
- **One repo at a time.** It does not link services across repos.
- **Windows** builds are produced but have not been tested.
- **Notes are instructions to an agent.** Review changes to `.moor/notes/` as carefully as changes to `CLAUDE.md`.

## Credits

The problem moorline works on, and the ideas of surfacing notes when a request matches them and of making parallel sessions aware of each other, come from [neurolane](https://github.com/ankur-dm/neurolane) by ankur-dm. moorline shares no code with it and takes a different route: neurolane has agents write and maintain a full map as a graph of notes, with change lanes tied to branches, while moorline derives the map and keeps notes for the rest. neurolane also maps connections between services and has a benchmark that runs real agents, which moorline does not.

## Develop

```sh
go test ./...
go run ./cmd/moor help
```

| Folder | What is in it |
| --- | --- |
| `internal/lang` | turns source into symbols, uses and fingerprints |
| `internal/index` | links them into a graph, reads history, ranks files |
| `internal/notes` | note files and their state |
| `internal/work` | context, impact, check and peers |
| `internal/agent` | hooks, MCP server and installer |
| `internal/evalx` | the benchmark |
| `internal/view` | the interactive map (`moor view`) |

To release, push a tag such as `v0.1.0`. A workflow tests, builds for macOS, Linux and Windows, and publishes the archives with checksums.

## License

[MIT](LICENSE)
