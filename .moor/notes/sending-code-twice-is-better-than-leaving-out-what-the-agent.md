---
type: decision
title: Sending code twice is better than leaving out what the agent cannot see
anchor: internal/agent/session.go#forgetAll sig=2b3d5efdc5 body=c5e00af4b2
anchor: internal/agent/session.go#ReadCode sig=4e23aba04f body=d5f3a596e4
---

Subagents share their parent's session id but not its context, and a server does not hear about compaction. So a reset clears every session, code shown only in part never counts as seen, and what is left out is always named together with the way to print it.
