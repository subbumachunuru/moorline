---
type: rule
title: No dependencies outside the standard library
scope: go.mod
forbid: ^\s*(require|replace)\b
severity: error
---

One binary that builds anywhere and is easy to audit is a main reason to use moorline.
