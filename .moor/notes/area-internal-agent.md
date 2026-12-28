---
type: area
title: What internal/agent is for
anchor: internal/agent/ sig=170b1c508f body=170b1c508f
---

Connects moorline to coding agents: Claude Code hooks, an MCP server, slash commands and the installer. Hooks must stay silent when anything fails, and may hold an agent back only once. session.go remembers what a session was given, so that nothing is sent twice; after a compaction every session forgets, because sending too much is cheaper than leaving out what the agent cannot see. The installer changes only text between its own marks.
