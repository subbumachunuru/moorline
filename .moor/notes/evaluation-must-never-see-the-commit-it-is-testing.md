---
type: gotcha
title: Evaluation must never see the commit it is testing
anchor: internal/evalx/eval.go#at sig=11a42d73be body=dc05b0c91d
terms: benchmark, leak
---

Both the files and the history must come from the parent commit. Reading history from HEAD once would be faster, but it would put the answer in the index and make the scores meaningless.
