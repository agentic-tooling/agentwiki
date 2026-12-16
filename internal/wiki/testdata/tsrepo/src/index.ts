import { clamp, slugify, titleCase, unique, wordCount } from "./lib/text";

export function summarize(input: string): string {
  return titleCase(slugify(input));
}

export const stats = (input: string) => ({
  words: wordCount(input),
  unique: unique(input.split(" ")).length,
  bounded: clamp(input.length, 0, 80),
});
