# src/lib

[Wiki index](../index.md)

_No overview prose yet. Run `agentwiki generate --harness claude` to write one._

## Files

| File | Language | Lines | Generated |
| --- | --- | --- | --- |
| `src/lib/text.ts:1-19` | typescript | 19 | no |

## Symbols

| Symbol | Kind | Signature | Citation |
| --- | --- | --- | --- |
| `slugify` | func | `function slugify(value: string): string` | `src/lib/text.ts:1-3` |
| `titleCase` | func | `function titleCase(value: string): string` | `src/lib/text.ts:5-7` |
| `wordCount` | func | `function wordCount(value: string): number` | `src/lib/text.ts:9-11` |
| `unique` | func | `function unique(values: string[]): string[]` | `src/lib/text.ts:13-15` |
| `clamp` | func | `function clamp(value: number, low: number, high: number): number` | `src/lib/text.ts:17-19` |

## Depends On

- No imports are indexed for this module.

## Depended On By

- [src](src.md)

## Dependency Diagram

<!-- agentwiki:dependency-diagram -->

```mermaid
graph LR
  m_src["src"]
  m_src-lib["src/lib"]
  m_src --> m_src-lib
  classDef subject stroke-width:3px
  class m_src-lib subject
```
