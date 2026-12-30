# The workspace contract's step vocabulary

The [native CLI driver](../../conformance/native/workspace.py), TypeScript
wrapper and Python wrapper run the same [workspace cases](../../conformance/workspace/cases.json).
The CLI and Python wrapper share [step handling](../../packages/stow-s3-py/tests/workspace_contract.py).
The [native controls](../../conformance/native/test_workspace.py) check flag
handling, output channels and refusal details.

## Why this page is checked

A field can appear in a case without any driver reading it. This happened
with `documentFields`: a test confirmed that a document existed without
checking its contents. Exercise a failing value whenever adding a field.
The former Go tests for exact field-set agreement retired with that driver.
The current checks do not establish automated parity with this table.

## The fields

| Field | Type | What it does |
|---|---|---|
| `id` | string | The step's claim, written as a sentence. It becomes the subtest name, so it is what a reviewer checks the code against. |
| `verb` | string | The `workspace` subcommand. `noop` and `read` are the two that do not invoke one. |
| `args` | object | Flags passed to the verb, as strings. |
| `registry` | string | `a` for the driver's own registry, `default` for whatever the binary resolves with no `--registry-dir`. |
| `team` | string | `--team`, for the verbs that take it. |
| `root` | string | The tree a `read` step reports on. |
| `manifest` | object | A task manifest for `prepare`: `root`, `team`, and `inputs` stated as bodies rather than paths, because a path would be a fact about the machine that wrote the case file. |
| `write` | array | Files to put into the workspace, the way an agent editing one would. |
| `remove` | string | A path to take away, so the next step runs against a workspace whose files are gone. The caller deleting their own project. Without it a case file can only ever prove that `prune` does nothing, because a directory that is present is never prunable. |
| `documentFields` | object | Fields of the document the step wrote, checked by opening it at the same `--output` its verb was given. |
| `includeAdopted` | bool | `prune`'s opt-in to forgetting a caller's entry. A typed field rather than an `args` entry because `args` are strings, and `"true"` as a string is how a case asserts a flag that was never set. |
| `capture` | object | Field-to-capture-name, for values later steps substitute as `{{name}}`. |
| `expect` | object | Field paths against the verb's JSON, with `equals`, `notEquals`, `matches`, `length`, `minLength`, `min`, and `absent`. Dotted and indexed paths (`results[0].reason`) are resolved by one pass. |
| `alsoWritten` | string | A file the verb must have created, by name. |
| `renameInTransit` | object | Builds a substituted document: the named change is moved to a different path in the change list and the content map together, and the result re-encoded. How a document altered on the way to a receiver is stated as a refusal. |
| `returns` | string | `stdout` or `file`. The two verbs taking `--output` disagree, and that disagreement is the contract rather than an inconsistency to smooth over. |
| `tamper` | string | Corrupt a document the scenario really produced, so a refusal has to come from the digest rather than from a file that simply is not there. |
| `fail` | object | `contains`: the refusal the step expects. A step with neither `expect` nor `fail` asserts nothing, and the harness rejects it. |

## Two rules the drivers must not break

**Every driver must implement every field.** Include a case that would
fail if any driver ignored the field.

**Every driver must isolate the default registry.** Some commands omit
`--registry-dir`. Always give them a private home, including `HOME`,
`XDG_CONFIG_HOME` and `APPDATA`. See the [TypeScript setup](../../packages/stow-s3/test/workspace-contract-isolation.ts)
and [Python setup](../../packages/stow-s3-py/tests/workspace_contract.py).
The native CLI driver checks that the returned default registry is under
the temporary working directory.
