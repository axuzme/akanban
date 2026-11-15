import { render } from "@testing-library/react";
import { axe } from "vitest-axe";
import { describe, expect, it, vi } from "vitest";
import type { Card, Column } from "../src/api/types";
import { Column as ColumnView } from "../src/components/Column";

const column: Column = { id: "todo", version: "1", board_id: "b", name: "A fazer", rank: "server", category: "other", implicit: false };
const card: Card = { id: "one", version: "1", board_id: "b", column_id: "todo", title: "Ler contrato", rank: "server", priority: "normal", all_day: false, description_format: "markdown" };
describe("accessible column", () => {
  it("has no axe violations", async () => { const view = render(<ColumnView column={column} cards={[card]} columns={[column]} readOnly={false} onGrab={vi.fn()} onMove={vi.fn()} onOpen={vi.fn()} />); expect(await axe(view.container)).toHaveNoViolations(); });
});
