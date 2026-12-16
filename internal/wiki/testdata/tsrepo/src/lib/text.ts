export function slugify(value: string): string {
  return value.toLowerCase().replace(/[^a-z0-9]+/g, "-");
}

export function titleCase(value: string): string {
  return value.charAt(0).toUpperCase() + value.slice(1);
}

export function wordCount(value: string): number {
  return value.split(/\s+/).filter(Boolean).length;
}

export function unique(values: string[]): string[] {
  return Array.from(new Set(values));
}

export function clamp(value: number, low: number, high: number): number {
  return Math.min(Math.max(value, low), high);
}
