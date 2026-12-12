---
type: decision
title: Hooks stay silent when something fails
anchor: internal/agent/hook.go#Hook sig=4614253868 body=cae2e1aef4
---

A hook runs on every prompt and edit. An error there would interrupt work that has nothing to do with moorline, so errors show only with MOOR_DEBUG set.
