---
type: rule
title: Lexer tokens must not change
anchor: internal/lang/lexer.go#lex sig=0210d82068 body=ddb8a5385f
terms: fingerprint
---

Notes in users' repositories store hashes of token text. If the lexer splits or joins tokens differently, every note they have turns stale at once. The comparison of two versions joins operators in its own pass (joinOperators) for this reason.
