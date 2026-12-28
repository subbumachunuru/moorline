# moorline

moorline gives AI coding agents a map of your code, notes that know when they have gone out of date, and a second pair of eyes for corner cases: before the code is written, while it changes, and at review.

Agents waste most of their reading on finding the right place, and they break rules that are written down nowhere. The usual fix is a big `CLAUDE.md` or a hand-kept knowledge base. Both rot: the code changes, the notes do not, and the agent trusts them anyway.

moorline splits the problem in two:

- **What the code can say, moorline reads itself.** Files, symbols, callers, tests, which files change together, and the words your commits use for each file. There is nothing to write and nothing to keep up to date.
- **What the code cannot say, you write as a note, moored to the code it is about.** Each note carries a fingerprint of that code. When the code changes, the note is marked, and the agent is told not to rely on it until someone confirms it.

It is one binary of about 5 MB with no dependencies, no server, no database and no API key. Your code never leaves your machine.

```console
$ moor review --pr 42
Risk: critical. `src/order.ts#canRefund`: an access check changed.
Worth 3 independent reviews, and a person who knows this code.

1. src/order.ts#canRefund  L10  (body changed)
   deals with money; no test seems to reach it
   ! an access check was removed: if user.role !== 'admin'. Who can get here now?

2. src/order.ts#average  L3  (body changed)
   ! an early exit was removed: if o.items.length === 0. What happens now in that case?
   ? L4 Divides by `o.items.length`. What if it is zero?
   tests: src/order.test.ts
```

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
    Map["Code map<br/>(cached in .git)"] --> C["context, read, area,<br/>impact, show"]
    Notes["Notes, lessons and summaries<br/>in .moor/, with fingerprints"] --> C
    Map --> K["plan, check, review, peers"]
    Notes --> K
    C --> Agent["AI agent<br/>(hooks, MCP or CLI)"]
    K --> Agent
```

### Find the right place

`moor context "<request>"` takes the request in plain words and returns the files, functions, tests and notes that matter, within a token budget. It ranks functions across the whole project, so a file that holds most of the answer gets most of the room.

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

### Read only what matters

`moor read "<request>"` prints the code itself: the functions that fit best in full, long ones cut down to the lines that matter, and the rest by name, within 4,000 tokens or the `--budget` you give. The best of what did not fit is named. Keys, private keys and passwords are hidden, as far as they can be recognised.

It sends nothing twice. Code that an agent's session has seen, and that did not change since, not even in a comment, is named and not printed again. `--fresh` prints everything and remembers nothing. That is for subagents, which share their parent's session but cannot see what it saw. The session comes from `CLAUDE_CODE_SESSION_ID`, which Claude Code sets, or from `--session`; without one, everything is printed every time. After Claude Code compacts a conversation, everything may be sent again.

`moor show <Symbol>` prints one definition with its callers and notes, so nobody has to open a 1,600-line file for 20 lines.

### See what a change reaches

`moor impact <Symbol>` lists callers, the tests to run, and files that usually change too. Links that were guessed from a method name are marked as likely, and when no caller is certain it says so and lists the places to check.

### Find the corner cases first

`moor plan "<feature>"` answers "what could go wrong?" before any code is written. It lists the code the feature will touch and the cases that code already stops for, every status or enum value that needs a decision, bugs that were fixed there before, other branches working on the same files, the tests to extend, and the corner cases that this kind of feature usually forgets.

### Finish the change

`moor check` compares the old and new version of every function you changed, and reports:

| It looks for | Such as |
| --- | --- |
| checks that went away | an empty-list guard, half of a condition, a permission check |
| limits and conditions that flipped | `>=` that became `>`, `&&` that became `\|\|`, a lost `not` |
| errors that get lost | a removed or emptied `catch`, an unchecked `err`, a dropped `await`, a missing `close()` |
| places that were missed | callers of a changed function, uses of a removed field, code that handles every status but the new one |
| tests that got weaker | tests that were skipped, removed, or check less |
| things that should not ship | keys and passwords (reported, but not printed), merge conflicts, debugger stops, settings nobody documented |
| project rules and notes | lines that break a rule, files that must change together, notes that may be untrue now |
| new code that repeats old code | even when it was renamed |

A check that moved to a helper, was turned around, or was replaced by another one does not count as removed. If a finding is wrong, put `moor:ignore` and the reason in a comment on that line. It never silences an error, a secret or a project rule, and the report says how many findings it silenced. A review checks a change against the project's rules as they were before it; a change that edits `.moor/` is rated high and says so.

It exits with 1 when there is an `error`, so it also works in CI. Add `--strict` to fail on warnings too.

### Review a change

`moor review` rates a whole change from low to critical, puts the riskiest code on top, and asks a question about each line that usually hides a corner case: a division, a first item, a request without a time limit, two writes without a transaction.

```sh
moor review                 # this branch, with uncommitted work
moor review some-branch     # another branch or commit
moor review --pr 42         # a pull request, without checking it out
moor review --coverage coverage/lcov.info
```

With a coverage report (lcov, Go, Cobertura or JaCoCo) it also names the new lines that no test runs. When it reviews uncommitted work, it finds a fresh report in its usual place by itself; a report that is committed to the repository is never used that way. `--pr` compares with origin's main branch as it is now; for a pull request stacked on another branch, name that branch with `--base`.

**Several models are better than one.** `moor install claude` adds the command `/moor-review`. It rates the change, suggests models that fit the risk, lets you pick, starts one independent reviewer per model, and then checks each finding against the code before it reports anything.

Each reviewer starts from a **review pack**, not from whole files. `moor review --pack` prints each changed function with its change marked, the lines that call it, its tests, the questions about it, and what the project learned before, the riskiest first. Changes that do not fit into the budget are listed by name, or counted by file or folder when there are very many; binary files are listed too. What the author of the change wrote into the project's notes is shown as their claim, apart from what the project knew before. At the end, `/moor-review` asks which confirmed problems to keep as lessons, and which wrong findings to remember as dismissed.

### On every pull request

```yaml
# .github/workflows/review.yml
name: review
on: pull_request
concurrency:
  group: moorline-${{ github.event.pull_request.number }}
  cancel-in-progress: true
permissions:
  contents: read
  pull-requests: write
jobs:
  moorline:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - uses: subbumachunuru/moorline@v0.3.0
        # with:
        #   fail-on: critical
```

It keeps one comment per pull request up to date. Pull requests from forks get a read-only token from GitHub, so their review goes to the job summary instead. Use `pull_request` and not `pull_request_target`, which would give code from strangers your secrets.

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

### Build up a memory of the project

Notes also hold what the project learned the hard way, and what each part of it is for.

**Lessons from history.** `moor learn` finds past fixes, reverts and changes whose messages explain what broke and why, and whose code still exists. With Claude Code, `/moor-learn` turns them into short drafts and asks you which ones to keep. A draft is not used for anything until you approve it, and a commit that you turn down does not come back.

**Lessons from reviews.** A confirmed problem can become a note of type `lesson`. It is shown to whoever plans, changes or reviews that code. A finding that was wrong can become a note of type `dismissed`, with the reason. Reviewers see it, and a `moor check` warning of that kind stays silent until the code changes. Errors, secrets and project rules cannot be dismissed. A dismissal about a function with overloads holds until any of them changes. In a review, neither can anything that the change under review dismisses itself: it is shown with the reason it gives.

**What each part is for.** `moor area` splits the project into areas, and `moor area <folder>` prints one: a short summary, its entry points, what uses it, bugs fixed there and its notes. Only the summary is written by hand, or by your agent with `/moor-areas`. It is marked stale when the area gains or loses a file or a public name, and not at every edit. `moor context` adds its first sentence.

### With Claude Code, it happens by itself

Hooks add context to each request, speak up after an edit only when there is something new to say (such as a check that just went away), and hold the agent back at the end once if there is an `error`. Nothing is repeated within a session, edits are never blocked, and the hooks do nothing for a teammate who has not installed moorline.

## Does it find corner cases?

Three measures, all of which you can run on your own repo. The first eight projects were not used to tune the checks (axios, click, echo, fd, gson, moshi, serilog, trpc). The other ten were (cobra, express, flask, gin, hono, jsoup, okhttp, requests, ripgrep, zod).

| | Fresh projects | Tuned on |
| --- | --- | --- |
| Planted mistakes that `moor check` sees (`moor eval --mistakes`) | 95% of 2,335 | 96% of 2,688 |
| Accepted commits that get no warning (`moor eval --checks`) | 89% of 800 | 89% of 1,000 |
| **Real past bug fixes, undone, that it flags** | **16% of 700** | **13% of 804** |

Read the last row twice. Planted mistakes are the kinds the checks look for. Most real bugs are wrong ideas, not missing checks, and no rule can see those. So `moor check` is a cheap net for a certain kind of slip, and `moor review` tells reviewers where to look. Neither replaces a review, which is why `/moor-review` puts independent models on top and then checks what they say.

## Does it save tokens, and is it still right?

The question is the message of a past commit, and the answer is the functions that commit changed. The map is rebuilt from the commit before, so it cannot look ahead. Run `moor eval` to see it for your own repo. These are averages over the same projects as above, with up to 40 commits each:

| | Tokens | Right functions named, fresh projects | Tuned on |
| --- | --- | --- | --- |
| `moor context` as the prompt hook uses it | 630 | 75% | 72% |
| `moor context` | 870 | 79% | 79% |
| `moor read` | 3,800 | 81%, and 55% in full | 80%, and 56% in full |
| The right files, read whole | 8,600 (fresh), 10,700 | 100% | 100% |

- Before version 0.3, `moor context` named 51% of the right functions in about 720 tokens.
- An agent that opens the top five files whole reads about 31,000 tokens on the fresh projects.
- Review packs for 358 past commits took less than a tenth of the tokens of the changed files, about 2,700 against 29,000. No changed line of text was missing: each was in the pack, or its file was in the list of what did not fit.
- Commit messages often name what they changed. Real requests are vaguer, so expect lower numbers for them.
- "In full" is a hard measure: the exact functions that were changed, with nothing to go by but a commit message.
- Matching the words inside function bodies, and each function's own past commits, did not help, so they were left out.

**Does an agent do better work with it?** That is the question that counts, and it has **not** been measured yet. `moor eval --agent claude --test "<your test command>"` is there to do so. It takes past bug fixes whose tests fail before the fix and pass after it, lets the agent fix each one with and without moorline, and compares solved tasks, tokens and cost. It works in copies outside your working tree. Both sides may edit files and run that test command, and nothing else but `moor` for the one side; settings of your own computer are left out, and the side without moorline gets a copy from which it was removed. Runs that were cut off do not count towards cost. The agent starts only with `--yes`: signed in with a subscription, it takes from your plan's limits, and with an API key or extra usage it is billed. `--max-cost` limits each run, to 1 dollar at API prices unless you say otherwise.

## Does it find the right files?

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

Speed, on okhttp (800 files, 146,000 lines) on a MacBook Air: 0.7 s for the first run and 0.4 s after that. On flask, the hook that runs on each prompt takes about 0.04 s.

## Limits

- **Languages.** Go, JavaScript, TypeScript, Python, Java, Kotlin, C# and Rust are read symbol by symbol. Other text files are searched by their words only.
- **Callers are read from source, not from a compiler.** Reflection, dependency injection, config and heavily dynamic code are invisible. moorline prefers to miss a link rather than invent one, so treat an empty list as "none found", not "none exist".
- **A finding is a lead, not a verdict.** moorline cannot know what a change was meant to do. An empty report does not mean that the change is right.
- **Lessons are only as good as their reasons.** `moor learn` finds messages that explain something. It cannot tell whether the explanation is right, which is why you approve each one.
- **One repo at a time.** It does not link services across repos.
- **Windows** builds are produced but have not been tested.
- **Notes are instructions to an agent.** Review changes to `.moor/notes/` as carefully as changes to `CLAUDE.md`.

## Credits

The problem moorline works on, and the ideas of surfacing notes when a request matches them and of making parallel sessions aware of each other, come from [neurolane](https://github.com/ankur-dm/neurolane) by ankur-dm. moorline shares no code with it and takes a different route: neurolane has agents write and maintain a full map as a graph of notes, with change lanes tied to branches, while moorline derives the map and keeps notes for the rest. neurolane also maps connections between services, which moorline does not, and has a benchmark that runs real agents. moorline has one too since version 0.3, but no results to show yet.

## Develop

```sh
go test ./...
go run ./cmd/moor help
```

| Folder | What is in it |
| --- | --- |
| `internal/lang` | turns source into symbols, uses and fingerprints, and compares two versions of a function |
| `internal/index` | links them into a graph, reads history, ranks files |
| `internal/notes` | note files and their state |
| `internal/work` | context, read, impact, plan, check, review, packs, areas, lessons and peers |
| `internal/agent` | hooks, MCP server, slash commands, session memory and installer |
| `internal/evalx` | the benchmarks |
| `internal/view` | the interactive map (`moor view`) |

To release, push a tag such as `v0.1.0`. A workflow tests, builds for macOS, Linux and Windows, and publishes the archives with checksums.

## License

[MIT](LICENSE)
