# UIProof native engine fork (development source)

This is a deliberately narrow, independently maintained fork of
[go-quickjs](https://github.com/go-quickjs/go-quickjs), a pure-Go ECMAScript
engine by The go-quickjs Authors. It retains the original MIT LICENSE and
NOTICE. This is not an upstream release or a claim of upstream endorsement.

Exact upstream source:
[d0a94013f9ff8082344d5af696bdda342f1bf1ed](https://github.com/go-quickjs/go-quickjs/commit/d0a94013f9ff8082344d5af696bdda342f1bf1ed).

The engineering reason for this fork is to enable the standalone native
UIProof source checker: applications consuming UIProof should not require
Node.js, Playwright, a browser, another JavaScript process or a JVM.
UIProof's own producer conformance remains independent and may use Node
and actual browser engines.

The exact reviewed functional patch is
`UIPROOF_ENGINE_PATCH.diff`, SHA-256
`b5a67c0e3bf5c8fdfbe7d462fdcc1cbe411f8e9936fb07afdbfa84e1b44b90f5`.
It adds isolated afterEvaluate promise-job ownership, exact native
execution-span observation and actual compiled-script, function and slot identity with real continuation/branch counters,
separate deterministic Date name-reference handling, and the existing
in-process byte-only Buffer compatibility admission, plus regression tests. The remaining source transformation is mechanical Go module/import
identity renaming (including nested development modules and existing layout
lock symbol names, not offsets) from `github.com/go-quickjs/go-quickjs` to
`github.com/darrenoakey/uiproof-quickjs`, so a downstream module can pin a
normal version without a local path replacement.

The next development revision adds the incremental exact source patch
`UIPROOF_ENGINE_DIRECTIVE_SPAN.diff` (SHA-256 `04c7ebd04a124c03fa35af9ce1ea5f0a17d7ce2d908dc9ad426d93526036a0e5`)
against the prior released fork source 5e0d29b9ad13accb79af205d87257aeb1fb53647.
It records actual parser-consumed statement spans for directive prologues,
including explicit and automatically inserted semicolons and string-start
ordinary expressions. It changes coverage observation, not language semantics.
The three focused regression cases exercise actual compiled slots and later
callback execution; downstream independent producer parity remains required.

The original license, upstream documentation, tests and third-party notices
remain present. The standalone proof checker and all UIProof-specific
semantics are maintained separately in
[UIProof](https://github.com/darrenoakey/uiproof).
This development source is not a proof-qualification or signed-release claim.
