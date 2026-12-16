# internal/store

[Wiki index](../index.md)

_No overview prose yet. Run `agentwiki generate --harness claude` to write one._

## Files

| File | Language | Lines | Generated |
| --- | --- | --- | --- |
| `internal/store/store.go:1-30` | go | 30 | no |

## Exported Symbols

| Symbol | Kind | Signature | Citation |
| --- | --- | --- | --- |
| `Store` | type | `Store struct { values []string }` | `internal/store/store.go:4-6` |
| `New` | func | `func New() *Store` | `internal/store/store.go:9-11` |
| `Add` | method | `func (s *Store) Add(value string)` | `internal/store/store.go:14-16` |
| `Len` | method | `func (s *Store) Len() int` | `internal/store/store.go:19-21` |
| `All` | method | `func (s *Store) All() []string` | `internal/store/store.go:24-26` |

## Depends On

- No imports are indexed for this module.

## Depended On By

- [root](root.md)

## Dependency Diagram

<!-- agentwiki:dependency-diagram -->

```mermaid
graph LR
  m_internal-store["internal/store"]
  m_root["."]
  m_root --> m_internal-store
  classDef subject stroke-width:3px
  class m_internal-store subject
```
