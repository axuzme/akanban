import { describe, expect, it, vi } from "vitest";
import { BoardClient } from "../src/api/client";

describe("BoardClient", () => {
  it("uses If-Match for a patch", async () => { const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify({ id: "c", version: "2", board_id: "b", column_id: "x", title: "new", rank: "r", priority: "normal", all_day: false, description_format: "markdown" }), { headers: { ETag: "v2" } })); const client = new BoardClient("/akanban/v1", fetcher); await client.patchCard("c", { title: "new" }, "v1"); expect(new Headers(fetcher.mock.calls[0]?.[1]?.headers).get("If-Match")).toBe("v1"); });
  it("exposes RFC 9457 conflicts rather than swallowing them", async () => { const fetcher = vi.fn().mockResolvedValue(new Response(JSON.stringify({ type: "urn:akanban:problem:version-conflict", title: "Conflict", status: 412, code: "version-conflict", current: {} }), { status: 412, headers: { "Content-Type": "application/problem+json" } })); await expect(new BoardClient("/akanban/v1", fetcher).patchCard("c", { title: "x" }, "v1")).rejects.toMatchObject({ status: 412, isConflict: true }); });
});
