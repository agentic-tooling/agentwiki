# Repository root

[Wiki index](../index.md)

_No overview prose yet. Run `agentwiki generate --harness claude` to write one._

## Files

| File | Language | Lines | Generated |
| --- | --- | --- | --- |
| `go.mod:1-3` | - | 3 | no |
| `main.go:1-20` | go | 20 | no |

## Exported Symbols

| Symbol | Kind | Signature | Citation |
| --- | --- | --- | --- |
| `Build` | func | `func Build(values []string) *store.Store` | `main.go:10-16` |

## Depends On

- [internal-store](internal-store.md)
- `fmt`

## Depended On By

- No indexed module imports this one.

## Dependency Diagram

<!-- agentwiki:dependency-diagram -->

```mermaid
graph LR
  m_internal-store["internal/store"]
  m_root["."]
  m_root --> m_internal-store
  classDef subject stroke-width:3px
  class m_root subject
```
