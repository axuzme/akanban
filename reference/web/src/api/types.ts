/* Generated from ../../spec/openapi.yaml with `npm run generate:types`.
 * The intentionally small aliases below keep this checked-in reference usable
 * without requiring generation during a read-only install. */
export type Id = string;
export type Version = string;
export type Priority = "low" | "normal" | "high" | "urgent";
export type Column = { id: Id; version: Version; board_id: Id; name: string; rank: string; category: string; implicit: boolean; color?: string; wip_limit?: number | null };
export type Card = { id: Id; version: Version; board_id: Id; column_id: Id; title: string; rank: string; priority: Priority; all_day: boolean; description_format: "markdown" | "plain"; description?: string | null; completed_at?: string | null };
export type CardCreate = Pick<Card, "title"> & Partial<Pick<Card, "column_id" | "description" | "description_format" | "priority" | "all_day">>;
export type CardPatch = Partial<Omit<CardCreate, "column_id">>;
export type Checklist = { id: Id; version: Version; card_id: Id; title: string; rank: string };
export type ChecklistItem = { id: Id; version: Version; checklist_id: Id; text: string; done: boolean; rank: string };
export type MoveRequest = { column_id?: Id; before_id?: Id; after_id?: Id };
export type Page<T> = { items: T[]; next_cursor: string | null; has_more: boolean };
export type Capabilities = { base_path: string; capabilities: { write: boolean; columns: boolean; columns_mutable: boolean; checklists: boolean; labels: boolean; comments: boolean; idempotency: boolean; etag: boolean; [key: string]: boolean | object }; limits: { page_max: number; [key: string]: number }; [key: string]: unknown };
