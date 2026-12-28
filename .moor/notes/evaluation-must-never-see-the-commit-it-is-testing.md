---
type: gotcha
title: Evaluation must never see the commit it is testing
anchor: internal/index/commit.go#At sig=1d2500a744 body=1c8b05b51f
terms: benchmark, leak
---

Both the files and the history must come from the parent commit. Reading history from HEAD once would be faster, but it would put the answer in the index and make the scores meaningless.
