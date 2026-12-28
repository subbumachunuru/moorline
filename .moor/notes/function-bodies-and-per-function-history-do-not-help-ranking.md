---
type: decision
title: Function bodies and per-function history do not help ranking
anchor: internal/index/search.go#Index.Symbols sig=2f1c9767aa body=d73df35886
terms: tokens, precision
---

Both were measured in December 2026 on ten projects, against ranking by names, docs and uses. Matching the words inside function bodies changed nothing, and the words of each function's own past commits made printing whole code slightly worse. Do not add them again without a new measurement.
