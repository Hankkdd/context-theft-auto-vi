// 對假路徑的程式碼片段執行真正的 eslint.config.js。
import { fileURLToPath } from 'node:url';
import { ESLint } from 'eslint';
import { describe, expect, it } from 'vitest';

const eslint = new ESLint({
  cwd: fileURLToPath(new URL('..', import.meta.url)),
});

async function ruleIds(filePath: string, code: string) {
  const [result] = await eslint.lintText(code, { filePath });
  if (!result) throw new Error(`沒有 lint 到 ${filePath}`);
  expect(result.messages.filter((m) => m.fatal)).toEqual([]);
  return result.messages.map((m) => m.ruleId);
}

const forms: [string, (spec: string) => string][] = [
  ['import', (s) => `import { a } from '${s}';\nexport const b = a;`],
  ['side-effect import', (s) => `import '${s}';`],
  ['type import', (s) => `import type { A } from '${s}';\nexport type B = A;`],
  [
    'inline type import',
    (s) => `import { type A } from '${s}';\nexport type B = A;`,
  ],
  ['re-export', (s) => `export { a } from '${s}';`],
  ['re-export all', (s) => `export * from '${s}';`],
  ['type re-export', (s) => `export type { A } from '${s}';`],
  ['dynamic import', (s) => `export const a = () => import('${s}');`],
  [
    'template dynamic import',
    (s) => `export const a = () => import(\`${s}\`);`,
  ],
  ['import() type', (s) => `export type A = import('${s}').A;`],
  [
    'import = require',
    (s) => `import a = require('${s}');\nexport const b = a;`,
  ],
  ['require', (s) => `export const a: unknown = require('${s}');`],
  ['vi.mock', (s) => `import { vi } from 'vitest';\nvi.mock('${s}');`],
];

const forbidden: [string, string][] = [
  ['src/core/queue.ts', '../features/a/index.js'],
  ['src/core/queue.ts', '../external/db/index.js'],
  ['src/core/queue.ts', '../main.js'],
  ['src/features/a/index.ts', '../b/index.js'],
  ['src/features/a/deep/x.ts', '../../b/index.js'],
  ['src/features/a/index.ts', '../../external/db/index.js'],
  ['src/features/a/index.ts', '..'],
  ['src/features/a/index.ts', '../shared.js'],
  ['src/features/shared.ts', './a/index.js'],
  ['src/features/a/index.test.ts', '../b/index.js'],
  ['src/external/db/index.ts', '../mail/index.js'],
  ['src/external/db/index.ts', '../../features/a/index.js'],
  ['src/other/x.ts', '../features/a/index.js'],
  ['src/features/a/index.ts', '../../other/x.js'],
  ['src/core/queue.ts', '../../test/helper.js'],
  ['src/core/queue.ts', '#features/a'],
  // prettier-ignore
  ['src/core/queue.ts', '{{name}}/features/a'],
  ['src/core/queue.ts', 'src/features/a/index.js'],
];

const allowed: [string, string][] = [
  ['src/core/queue.ts', './plugin.js'],
  ['src/core/flow/x.ts', '../plugin.js'],
  ['src/core/queue.ts', 'node:path'],
  ['src/features/a/index.ts', '../../core/plugin.js'],
  ['src/features/a/index.ts', './links.js'],
  ['src/features/a/deep/x.ts', '../links.js'],
  ['src/external/db/index.ts', '../../core/plugin.js'],
  ['src/external/db/index.ts', './run.js'],
  ['src/main.ts', './features/a/index.js'],
  ['src/main.ts', './external/db/index.js'],
];

const violates = async (file: string, code: string) =>
  (await ruleIds(file, code)).includes('local/boundaries');

describe.each(forms)('依賴方向：%s', (_name, code) => {
  it.each(forbidden)('擋下 %s -> %s', async (file, spec) => {
    expect(await violates(file, code(spec))).toBe(true);
  });

  it.each(allowed)('放行 %s -> %s', async (file, spec) => {
    expect(await violates(file, code(spec))).toBe(false);
  });
});

describe('繞路寫法', () => {
  it('擋下路徑不固定的 dynamic import', async () => {
    const code = 'export const a = (name: string) => import(name);';
    expect(await violates('src/core/queue.ts', code)).toBe(true);
  });

  it('擋下 triple-slash 的路徑引用', async () => {
    const code = '/// <reference path="../features/a/index.ts" />';
    expect(await ruleIds('src/core/queue.ts', code)).toContain(
      '@typescript-eslint/triple-slash-reference',
    );
  });
});

const lines = (n: number) =>
  Array.from({ length: n }, (_, i) => `export const v${i} = ${i};`).join('\n');

const body = (n: number) =>
  `export function f() {\n${'  console.log(1);\n'.repeat(n - 2)}}`;

const branches = (n: number) =>
  `export function f(x: number) {\n${'  if (x) x--;\n'.repeat(n - 1)}  return x;\n}`;

describe.each([
  ['max-lines', lines, 300],
  ['max-lines-per-function', body, 80],
  ['complexity', branches, 30],
])('技術債：%s', (rule, code, max) => {
  it('剛好在上限可以，超過就擋', async () => {
    const file = 'src/core/queue.ts';
    expect(await ruleIds(file, code(max))).not.toContain(rule);
    expect(await ruleIds(file, code(max + 1))).toContain(rule);
  });

  it('不管測試檔', async () => {
    for (const file of ['test/a.test.ts', 'src/core/queue.test.ts']) {
      expect(await ruleIds(file, code(max + 1))).not.toContain(rule);
    }
  });
});
