---
type: decision
title: moor:ignore cannot silence errors, secrets or rules
anchor: internal/work/risk.go#Project.dropIgnored sig=d5eb51d875 body=8a2b5e6a96
terms: ignore
---

Why: whoever writes the code also writes the mark, and in the GitHub Action that is a stranger's pull request. A reviewer found that one comment hid a leaked key. The mark silences warnings only, and the report counts what it silenced. The same limit holds for dismissed notes, and a dismissal that the change under review adds does not count in that review.
