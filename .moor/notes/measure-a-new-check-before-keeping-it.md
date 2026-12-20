---
type: decision
title: Measure a new check before keeping it
anchor: internal/evalx/noise.go#Checks sig=2d6af2f51b body=a67cdbd882
anchor: internal/evalx/mistakes.go#Mistakes sig=15b2ef930b body=cfe1440e09
terms: false alarm
---

A check that cries wolf gets ignored, and takes the good ones with it. Run moor eval --checks and --mistakes on several real projects that were not used to write the check. Aim for no warning on at least 85% of accepted commits. Report the undone bug fixes honestly: about one in seven.
