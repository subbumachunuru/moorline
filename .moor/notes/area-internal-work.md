---
type: area
title: What internal/work is for
anchor: internal/work/ sig=e0d8561bb0 body=e0d8561bb0
---

Answers every question an agent or reviewer asks: context, read, plan, impact, check, review, pack, area, learn and peers. Project (changes.go) holds one version of the repository, either the working tree or a commit; Between compares two versions into a Delta, and check, review and pack all start from that. Findings go through dropIgnored, which is the only place that silences anything. In a review, everything the change itself brings along (its notes, its file names, its .gitattributes) is a claim or a trap, never knowledge. Whoever adds output must keep three promises: stay inside the token budget, name what was left out, and never print a secret (HideSecrets).
