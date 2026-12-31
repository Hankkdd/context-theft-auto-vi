import js from '@eslint/js';
import tseslint from 'typescript-eslint';
import boundaries from './eslint/boundaries.js';

const limit = (max) => [
  'error',
  { max, skipBlankLines: true, skipComments: true },
];

export default tseslint.config(
  { ignores: ['dist/', 'coverage/'] },
  js.configs.recommended,
  tseslint.configs.recommended,
  {
    files: ['src/**/*.{js,mjs,cjs,jsx,ts,mts,cts,tsx}'],
    plugins: { local: { rules: { boundaries } } },
    rules: { 'local/boundaries': 'error' },
  },
  // 技術債。舊專案的既有問題用 eslint-suppressions.json 記下來。
  {
    ignores: ['test/**', '**/*.test.*'],
    rules: {
      'max-lines': limit(300),
      'max-lines-per-function': limit(80),
      complexity: ['error', 30],
    },
  },
);
