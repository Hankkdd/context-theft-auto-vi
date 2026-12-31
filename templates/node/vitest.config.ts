import { defineConfig } from 'vitest/config';

export default defineConfig({
  test: {
    // .only 會安靜跳過其他測試。
    allowOnly: false,
  },
});
