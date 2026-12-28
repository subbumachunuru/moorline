---
type: area
title: What cmd/moor is for
anchor: cmd/moor/ sig=20b32b7d47 body=20b32b7d47
---

The command line: it reads options, calls the other packages and prints. Each command is one case in run, and note, eval and init have their own functions. There is no logic here worth testing by itself, so keep it that way: anything that decides something belongs in internal/work. Commands that print for machines take --json. Exit code 1 means findings, 2 means moor itself failed.
