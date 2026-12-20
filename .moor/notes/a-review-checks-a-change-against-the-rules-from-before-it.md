---
type: decision
title: A review checks a change against the rules from before it
anchor: internal/work/review.go#Project.notesEdited sig=19e90ad310 body=45c7add003
terms: rules
---

Why: the Action reviews the pull request's own checkout, so a pull request could delete or weaken a forbid rule and pass. When a change edits or removes an existing note, the review loads notes from the base commit and rates the change high. New notes only add rules, so they apply at once.
