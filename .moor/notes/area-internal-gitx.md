---
type: area
title: What internal/gitx is for
anchor: internal/gitx/ sig=713e35906e body=713e35906e
---

Runs git and parses what it prints. Paths can hold spaces, quotes and line breaks, and names can start with a dash, so every command uses -z or unquote, and ends its options with -- or --end-of-options. Nothing here changes the working tree; pull requests are fetched into refs/moorline. Diffs are taken as text even where .gitattributes says otherwise.
