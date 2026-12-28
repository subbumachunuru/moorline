---
type: area
title: What internal/lang is for
anchor: internal/lang/ sig=7c79991c91 body=7c79991c91
---

Turns source text into symbols, uses and fingerprints, and compares two versions of a function. The lexer feeds a Go parser for Go and one shared walker (generic.go) for the other seven languages. edits.go finds checks and error handling that went away, and questions.go asks about corner cases. Input is often half-typed or hostile: nothing here may crash, hang or go quadratic. The lexer's tokens must never change, because notes in users' repositories store hashes of them. secrets.go hides keys for every package, and must run before a text is cut.
