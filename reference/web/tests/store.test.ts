import { describe, expect, it } from "vitest";
import { MutationQueue, emptyState, upsertCard } from "../src/state/store";
import type { Card } from "../src/api/types";

const card = (id: string, column_id = "todo"): Card => ({ id, version: "1", board_id: "board", column_id, title: id, rank: "server-owned", priority: "normal", all_day: false, description_format: "markdown" });
describe("state", () => {
  it("moves a cached card without manufacturing a rank", () => { const state = upsertCard(upsertCard(emptyState(), card("a")), card("a", "doing")); expect(state.cardsByColumn.todo).toEqual([]); expect(state.cards.a?.rank).toBe("server-owned"); });
  it("runs resource mutations in order", async () => { const queue = new MutationQueue(); const values: number[] = []; await Promise.all([queue.enqueue("a", async () => values.push(1)), queue.enqueue("a", async () => values.push(2))]); expect(values).toEqual([1, 2]); });
});
