import { afterEach, describe, expect, it } from "vitest";
import { guardFileDrops } from "./dropguard";

// drag dispatches a drag event of type carrying types on document.body.
function drag(type: string, types: string[]): Event {
  const e = new Event(type, { bubbles: true, cancelable: true });
  Object.defineProperty(e, "dataTransfer", { value: { types, dropEffect: "move" } });
  document.body.dispatchEvent(e);
  return e;
}

describe("guardFileDrops", () => {
  let stop = () => {};
  afterEach(() => stop());

  it("keeps a file dropped outside the composer from opening in the browser", () => {
    stop = guardFileDrops(document);
    expect(drag("dragover", ["Files"]).defaultPrevented).toBe(true);
    expect(drag("drop", ["Files"]).defaultPrevented).toBe(true);
  });

  it("leaves other drags alone", () => {
    stop = guardFileDrops(document);
    expect(drag("dragover", ["text/plain"]).defaultPrevented).toBe(false);
    expect(drag("drop", ["application/x-cove-tree"]).defaultPrevented).toBe(false);
  });

  it("stops guarding once undone", () => {
    guardFileDrops(document)();
    expect(drag("drop", ["Files"]).defaultPrevented).toBe(false);
  });
});

describe("guardFileDrops with a drop target", () => {
  it("keeps the target's drop effect", () => {
    const stop = guardFileDrops(document);
    const target = document.createElement("div");
    document.body.append(target);
    target.addEventListener("dragover", (e) => e.preventDefault());
    const e = new Event("dragover", { bubbles: true, cancelable: true });
    const dt = { types: ["Files"], dropEffect: "copy" };
    Object.defineProperty(e, "dataTransfer", { value: dt });
    target.dispatchEvent(e);
    expect(dt.dropEffect).toBe("copy");
    target.remove();
    stop();
  });
});
