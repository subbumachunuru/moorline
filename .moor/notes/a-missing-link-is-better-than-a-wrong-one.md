---
type: decision
title: A missing link is better than a wrong one
anchor: internal/index/resolve.go#resolver.guess sig=c3eda9d07a body=94106c68a9
anchor: internal/lang/lang.go#typeMap.add sig=349de00388 body=6a30503aa9
terms: callers, ambiguous
---

An agent acts on the callers it is given. A wrong caller sends it to edit unrelated code, while a missing one is covered by the "likely" and "check it" lists. So ambiguous names resolve to nothing, and guesses are marked.
