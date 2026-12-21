import "@testing-library/jest-dom/vitest";
import { afterAll, afterEach, beforeAll } from "vitest";
import { server } from "./server";

// Pure-logic files run under `// @vitest-environment node`, skipping jsdom
// and the DOM half of this setup (setup.dom.ts).
const dom = typeof document === "undefined" ? undefined : await import("./setup.dom");

beforeAll(() => server.listen({ onUnhandledFrame: "error" }));
afterEach(() => { server.resetHandlers(); dom?.cleanup(); });
afterAll(() => server.close());
