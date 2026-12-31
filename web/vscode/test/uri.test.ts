import { describe, expect, it } from "vitest";
import { route } from "../src/uri";

const id = "ses_" + "0123456789abcdefghjkmnpqrs";

describe("route", () => {
  it("/auth is auth", () => {
    const r = route("/auth", "code=c&state=s");
    expect(r.kind).toBe("auth");
    if (r.kind === "auth") expect(r.query.get("code")).toBe("c");
  });
  it("/session/<id> is a session, with the link's Jam", () => {
    expect(route(`/session/${id}`, "")).toEqual({ kind: "session", id, jam: "" });
    expect(route(`/session/${id}`, "jam=https%3A%2F%2Fb.example")).toEqual({ kind: "session", id, jam: "https://b.example" });
  });
  it("anything else is bad", () => {
    expect(route("/nope", "").kind).toBe("bad");
    expect(route("/hub", "").kind).toBe("bad");
    expect(route("/go/chn_0123456789abcdefghjkmnpqrs", "").kind).toBe("bad");
    expect(route("/session/ses_x", "").kind).toBe("bad");
    expect(route(`/session/${id}/x`, "").kind).toBe("bad");
  });
});
