import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

const here = dirname(fileURLToPath(import.meta.url));
const tokensCSS = readFileSync(resolve(here, '../styles/tokens.css'), 'utf8');

function extractBlock(selector: string): Record<string, string> {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const m = tokensCSS.match(new RegExp(`${escaped}\\s*\\{([\\s\\S]*?)\\}`));
  if (!m?.[1]) {
    throw new Error(`Could not find CSS block for ${selector} in tokens.css`);
  }
  const map: Record<string, string> = {};
  for (const match of m[1].matchAll(/--([a-z0-9-]+)\s*:\s*(#[0-9a-fA-F]{6})\s*;/g)) {
    const key = match[1];
    const val = match[2];
    if (key && val) map[key] = val;
  }
  return map;
}

const LIGHT = extractBlock(':root');
const DARK = { ...LIGHT, ...extractBlock("[data-theme='dark']") };

function token(map: Record<string, string>, name: string): string {
  const v = map[name];
  if (!v) throw new Error(`Missing token --${name} in tokens.css`);
  return v;
}

function relativeLuminance(hex: string): number {
  const clean = hex.replace('#', '');
  const r = parseInt(clean.slice(0, 2), 16) / 255;
  const g = parseInt(clean.slice(2, 4), 16) / 255;
  const b = parseInt(clean.slice(4, 6), 16) / 255;
  const lin = (c: number) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

function contrastRatio(a: string, b: string): number {
  const la = relativeLuminance(a);
  const lb = relativeLuminance(b);
  const lighter = Math.max(la, lb);
  const darker = Math.min(la, lb);
  return (lighter + 0.05) / (darker + 0.05);
}

function checkPalette(name: string, p: Record<string, string>) {
  describe(`${name} theme contrast — text AND structure (parsed from tokens.css)`, () => {
    const pairs: Array<[string, string, string, number]> = [
      // Text contrast on surface / canvas / rail / subtle (all >= 4.5:1)
      ['ink on surface', token(p, 'ink'), token(p, 'surface'), 14.0],
      ['ink on canvas', token(p, 'ink'), token(p, 'canvas'), 14.0],
      ['ink on rail', token(p, 'ink'), token(p, 'rail'), 14.0],
      ['ink-2 on surface', token(p, 'ink-2'), token(p, 'surface'), 7.0],
      ['ink-2 on canvas', token(p, 'ink-2'), token(p, 'canvas'), 6.5],
      ['ink-2 on rail', token(p, 'ink-2'), token(p, 'rail'), 6.5],
      ['ink-2 on subtle', token(p, 'ink-2'), token(p, 'subtle'), 6.5],
      ['ink-3 on surface', token(p, 'ink-3'), token(p, 'surface'), 4.5],
      ['ink-3 on canvas', token(p, 'ink-3'), token(p, 'canvas'), 4.5],
      ['ink-3 on rail', token(p, 'ink-3'), token(p, 'rail'), 4.5],
      ['ink-3 on selected', token(p, 'ink-3'), token(p, 'selected'), 4.5],

      // Action & semantic text
      ['accent on surface', token(p, 'accent'), token(p, 'surface'), 4.5],
      ['accent on canvas', token(p, 'accent'), token(p, 'canvas'), 4.5],
      ['accent on rail', token(p, 'accent'), token(p, 'rail'), 4.5],
      ['accent on accent-wash', token(p, 'accent'), token(p, 'accent-wash'), 4.5],
      ['on-accent on accent', token(p, 'on-accent'), token(p, 'accent'), 4.5],
      ['positive on surface', token(p, 'positive'), token(p, 'surface'), 4.5],
      ['positive on positive-wash', token(p, 'positive'), token(p, 'positive-wash'), 4.5],
      ['warning on surface', token(p, 'warning'), token(p, 'surface'), 4.5],
      ['warning on warning-wash', token(p, 'warning'), token(p, 'warning-wash'), 4.5],
      ['danger on surface', token(p, 'danger'), token(p, 'surface'), 4.5],
      ['danger on danger-wash', token(p, 'danger'), token(p, 'danger-wash'), 4.5],

      // Controls & structural separation floors
      ['control on surface', token(p, 'control'), token(p, 'surface'), 3.0],
      ['border on surface', token(p, 'border'), token(p, 'surface'), 1.35],
      ['border on canvas', token(p, 'border'), token(p, 'canvas'), 1.25],
      ['surface on canvas', token(p, 'surface'), token(p, 'canvas'), 1.07],
      ['selected on surface', token(p, 'selected'), token(p, 'surface'), 1.2],
    ];

    for (const [label, fg, bg, minRatio] of pairs) {
      it(`${label} >= ${minRatio}:1`, () => {
        expect(contrastRatio(fg, bg)).toBeGreaterThanOrEqual(minRatio);
      });
    }
  });
}

checkPalette('light', LIGHT);
checkPalette('dark', DARK);
