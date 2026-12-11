import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    environment: "jsdom",
    include: ["runtime.test.ts"],
    testTimeout: 15_000,
  },
});
