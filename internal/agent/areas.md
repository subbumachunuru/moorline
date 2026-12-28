---
description: Write or refresh the short summary of each part of the project
argument-hint: "[folder, or nothing for every area without a fresh summary]"
---
Write summaries for: $ARGUMENTS (nothing given means every area that is missing or stale, the largest first, and at most eight at a time).

1. Run `moor area`. It lists the areas and says which summaries are missing, stale or fresh. Leave the fresh ones alone.
2. For each area, run `moor area <folder>` for the facts, and read its entry points with `moor show <path>#<name>`. Open whole files only where that is not enough.
3. Write at most 150 words. The first sentence says what the area is for, and stands alone, because moorline shows it by itself. Then how the main pieces fit together, and what a newcomer gets wrong. Leave out lists of functions: moorline adds the entry points, users, past bugs and notes, and keeps them up to date.
4. Save it: `moor area <folder> --save "<summary>"`.
5. Tell the user which areas you wrote, and anything you were not sure of.

<!-- Written by moorline. Delete this line to keep your own version. -->
