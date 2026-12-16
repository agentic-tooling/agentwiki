# src

[Wiki index](../index.md)

_No overview prose yet. Run `agentwiki generate --harness claude` to write one._

## Files

| File | Language | Lines | Generated |
| --- | --- | --- | --- |
| `src/index.ts:1-11` | typescript | 11 | no |

## Symbols

| Symbol | Kind | Signature | Citation |
| --- | --- | --- | --- |
| `summarize` | func | `function summarize(input: string): string` | `src/index.ts:3-5` |
| `stats` | func | `stats = (input: string) => ({ words: wordCount(input), unique: unique(input.split(" ")).length, bounded: clamp(input.length, 0, 80), })` | `src/index.ts:7-11` |

## Depends On

- [src-lib](src-lib.md)

## Depended On By

- No indexed module imports this one.

## Dependency Diagram

<!-- agentwiki:dependency-diagram -->

```mermaid
graph LR
  m_src["src"]
  m_src-lib["src/lib"]
  m_src --> m_src-lib
  classDef subject stroke-width:3px
  class m_src subject
```
