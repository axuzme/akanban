import { vi } from "vitest";
import type { Capabilities, Card, Column } from "../src/api/types";

export type Call = { method: string; path: string; headers: Headers; body: unknown };
type Handler = (call: Call) => Response | undefined;

export const columns: Column[] = [
  { id: "todo", version: "1", board_id: "b", name: "A fazer", rank: "s1", category: "other", implicit: false },
  { id: "doing", version: "1", board_id: "b", name: "Fazendo", rank: "s2", category: "other", implicit: false },
];
export const cards: Card[] = [
  { id: "a", version: "1", board_id: "b", column_id: "todo", title: "Ler contrato", rank: "r1", priority: "normal", all_day: false, description_format: "markdown", description: "texto" },
  { id: "b", version: "1", board_id: "b", column_id: "doing", title: "Enviar proposta", rank: "r2", priority: "high", all_day: false, description_format: "markdown" },
];

/** O quê: monta o documento de discovery com flags ajustáveis. Onde: testes de capabilities. */
export const capabilities = (flags: Partial<Capabilities["capabilities"]> = {}): Capabilities => ({
  base_path: "/akanban/v1",
  capabilities: { write: true, columns: true, columns_mutable: true, checklists: false, labels: false, comments: false, idempotency: true, etag: true, ...flags },
  limits: { page_max: 100 },
});

/** O quê: cria uma Response JSON com ETag opcional. Onde: handlers dos testes. */
export const json = (body: unknown, init: { status?: number; etag?: string } = {}): Response =>
  new Response(JSON.stringify(body), { status: init.status ?? 200, headers: { "Content-Type": init.status && init.status >= 400 ? "application/problem+json" : "application/json", ...(init.etag ? { ETag: init.etag } : {}) } });

/**
 * O quê: fetch falso que serve o protocolo (discovery, colunas, cards, ETag) e delega o resto a `extra`.
 * Onde: testes de Board; registra todas as chamadas em `calls`.
 */
export function fakeFetch(caps: Capabilities, extra: Handler = () => undefined): { fetcher: typeof fetch; calls: Call[] } {
  const calls: Call[] = [];
  const fetcher = vi.fn(async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const url = new URL(String(input), "http://akanban.test");
    const call: Call = { method: init?.method ?? "GET", path: url.pathname + url.search, headers: new Headers(init?.headers), body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined };
    calls.push(call);
    const custom = extra(call);
    if (custom) return custom;
    if (url.pathname === "/.well-known/akanban") return json(caps);
    if (url.pathname === "/akanban/v1/boards/b/columns") return json({ items: columns, next_cursor: null, has_more: false });
    if (url.pathname === "/akanban/v1/boards/b/cards") {
      const columnId = url.searchParams.get("column_id");
      return json({ items: cards.filter((card) => !columnId || card.column_id === columnId), next_cursor: null, has_more: false });
    }
    const single = /^\/akanban\/v1\/cards\/([^/]+)$/.exec(url.pathname);
    const found = cards.find((card) => card.id === single?.[1]);
    if (single && call.method === "GET" && found) return json(found, { etag: `"v-${found.id}"` });
    return json({ type: "about:blank", title: "Not found", status: 404, code: "not-found" }, { status: 404 });
  });
  return { fetcher: fetcher as unknown as typeof fetch, calls };
}
