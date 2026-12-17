import { defineConfig } from "vitest/config";

// lydite's vitest runner passes --coverage with its own reporter and report
// directory, so the provider and the measured scope are the only coverage
// settings declared here: without @vitest/coverage-v8 installed and named, an
// instrumented run fails before any test executes.
export default defineConfig({
  test: {
    environment: "jsdom",
    include: ["src/**/*.test.{ts,tsx}"],
    coverage: {
      provider: "v8",
      include: ["src/**/*.{ts,tsx}"],
    },
  },
});
