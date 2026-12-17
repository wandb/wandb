# GraphQL operation catalog

This package turns an exact operation selector and already encoded variables
into a GraphQL HTTP POST body. It sends no requests. The compiler factors
repeated fragments into a shared dictionary and keeps generated query text
intact, including whitespace.

The catalog covers the operation vocabulary. Selection of an operation,
feature negotiation, compatibility rewrites, authentication, pagination,
response handling, and higher-level SDK behavior remain outside it. There
is no learned routing in this package.

## Use the catalog

Python 3.12 and the standard library suffice for lookup and dispatch.

```python
from experimental.wire_sdk.operations import payload, selectors, signature

print(selectors("UpsertBucket"))
print(signature("UpsertBucket@go"))
body = payload("UpsertBucket@go", {"name": "example", "project": "demo"})
```

```sh
python -m experimental.wire_sdk.operations list Run
python -m experimental.wire_sdk.operations request Viewer
python -m experimental.wire_sdk.operations request RunResumeStatus '{"name":"example"}'
```

Names are case sensitive. Ambiguous names raise an error listing exact choices.
A language suffix identifies the source. If one language has multiple variants,
the selector includes the first eight hex digits of the document SHA-256.
The compiler checks for collisions. Only the GraphQL name goes into
`operationName`. Selectors may change when SDK documents change.

Variables stay separate from the query. Dispatch rejects undeclared variables,
missing required variables, and null for non-null declarations. Callers supply
JSON-compatible values, including any required JSONString encoding. GraphQL
defaults stay in the document. Type coercion and schema validation belong to
the server.

## Rebuild and verify

Run from the repository root with Git and the build dependency
`graphql-core==3.3.2`. Only `build` writes the text catalog. `check` compares
it byte for byte with a fresh compilation. Both print inventory and size data.

```sh
python -m experimental.wire_sdk.operations build
python -m experimental.wire_sdk.operations check
python -m unittest experimental.wire_sdk.operations.test_operations
```

The compiler reads tracked files in `wandb/`, `core/` and
`tools/graphql_codegen/`, excluding vendor, tests and the system monitor.
It recognizes named operations in Python string literals and Go raw strings.
It expands a finite set of templates for runs, files, sweeps, artifact use,
and launch queues. It never imports scanned SDK modules or executes source
expressions. Arbitrary generated queries, anonymous operations and caller
supplied documents are outside the count. A future template may need a new
extraction rule.

## Measured scope

| Inventory | Count |
| --- | ---: |
| Generated Python / Go sites | 79 / 48 |
| Inline Python sites | 51 |
| Recognized sites with no supported expansion | 0 of 178 |
| Distinct documents / names | 193 / 160 |
| Names requiring a qualified selector | 19 |
| Shared fragment strings / references | 57 / 239 |

All 127 source `.graphql` operations match generated variable signatures,
including defaults. After normalizing document formatting and definition
order, 109 match exactly. The remaining 18 match after removing standalone
`__typename` fields. The catalog preserves the generated form. GraphQL Core
checks syntax, fragment dependencies and variable declarations without using
a server schema. Tests round-trip all 193 documents and independently compare
the Viewer, RunResumeStatus and Go UpsertBucket query strings with the
recorded local SDK fixtures. The fixtures contain normalized variables, so
these checks establish query text fidelity only for those three captures.

| Component | UTF-8 bytes | gzip bytes |
| --- | ---: | ---: |
| Concatenated query strings alone | 100,324 | 10,848 |
| Catalog with selectors and signatures | 101,226 | 13,598 |
| Runtime module | 1,883 | 831 |

Sizes use separate gzip streams in Python 3.12. The catalog includes lookup
and validation data. Raw queries compress well on their own. The runtime
measurement excludes the CLI, compiler, interpreter and parent package.
