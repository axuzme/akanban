import { ApiError, asProblem } from "./errors";
import type { Capabilities, Card, CardCreate, CardPatch, Column, Id, MoveRequest, Page } from "./types";

type RequestOptions = { method?: "GET" | "POST" | "PATCH" | "DELETE"; body?: unknown; etag?: string; idempotencyKey?: string; signal?: AbortSignal };
export type WithEtag<T> = { data: T; etag?: string; replayed: boolean };

/** O quê: cliente fetch do protocolo (ETag, Idempotency-Key, problem+json). Onde: injetado em Board e hooks. */
export class BoardClient {
  private readonly etags = new Map<string, string>();
  constructor(private readonly baseUrl = "/akanban/v1", private readonly fetcher: typeof fetch = fetch) {}

  /** O quê: monta a URL absoluta de um caminho do protocolo. Onde: request. */
  private url(path: string): string {
    // Discovery is deliberately rooted outside the versioned API prefix.
    return path.startsWith("/.well-known/") ? path : `${this.baseUrl.replace(/\/$/, "")}${path}`;
  }
  /** O quê: devolve o último ETag visto para o caminho. Onde: Board, ao reenviar após conflito 412. */
  etag(path: string): string | undefined { return this.etags.get(path); }
  /** O quê: executa a chamada HTTP com If-Match/Idempotency-Key e converte erros em ApiError. Onde: todos os métodos do cliente. */
  async request<T>(path: string, options: RequestOptions = {}): Promise<WithEtag<T>> {
    const headers = new Headers({ Accept: "application/json" });
    if (options.body !== undefined) headers.set("Content-Type", options.method === "PATCH" ? "application/merge-patch+json" : "application/json");
    if (options.etag) headers.set("If-Match", options.etag);
    if (options.idempotencyKey) headers.set("Idempotency-Key", options.idempotencyKey);
    const response = await this.fetcher(this.url(path), { method: options.method ?? "GET", headers, body: options.body === undefined ? undefined : JSON.stringify(options.body), credentials: "same-origin", signal: options.signal });
    if (!response.ok) {
      let body: unknown;
      try { body = await response.json(); } catch { body = undefined; }
      const retry = response.headers.get("Retry-After");
      throw new ApiError(response.status, asProblem(body, response.status), retry ? Number(retry) : undefined);
    }
    const etag = response.headers.get("ETag") ?? undefined;
    if (etag) this.etags.set(path, etag);
    const data = (response.status === 204 ? undefined : await response.json()) as T;
    return { data, etag, replayed: response.headers.get("Idempotent-Replayed") === "true" };
  }
  /** O quê: chamada tipada de capabilities. Onde: hooks e Board. */
  capabilities(): Promise<WithEtag<Capabilities>> { return this.request<Capabilities>("/.well-known/akanban"); }
  /** O quê: chamada tipada de columns. Onde: hooks e Board. */
  columns(boardId: Id, cursor?: string): Promise<WithEtag<Page<Column>>> { return this.request(`/boards/${encodeURIComponent(boardId)}/columns${cursor ? `?cursor=${encodeURIComponent(cursor)}` : ""}`); }
  /** O quê: chamada tipada de cards. Onde: hooks e Board. */
  cards(boardId: Id, columnId?: Id, cursor?: string): Promise<WithEtag<Page<Card>>> {
    const query = new URLSearchParams(); if (columnId) query.set("column_id", columnId); if (cursor) query.set("cursor", cursor);
    return this.request(`/boards/${encodeURIComponent(boardId)}/cards${query.size ? `?${query}` : ""}`);
  }
  /** O quê: chamada tipada de card. Onde: hooks e Board. */
  card(id: Id): Promise<WithEtag<Card>> { return this.request(`/cards/${encodeURIComponent(id)}`); }
  /** O quê: chamada tipada de createCard. Onde: hooks e Board. */
  createCard(boardId: Id, input: CardCreate, key: string): Promise<WithEtag<Card>> { return this.request(`/boards/${encodeURIComponent(boardId)}/cards`, { method: "POST", body: input, idempotencyKey: key }); }
  /** O quê: chamada tipada de patchCard. Onde: hooks e Board. */
  patchCard(id: Id, input: CardPatch, etag: string): Promise<WithEtag<Card>> { return this.request(`/cards/${encodeURIComponent(id)}`, { method: "PATCH", body: input, etag }); }
  /** O quê: chamada tipada de deleteCard. Onde: hooks e Board. */
  deleteCard(id: Id, etag: string): Promise<WithEtag<void>> { return this.request(`/cards/${encodeURIComponent(id)}`, { method: "DELETE", etag }); }
  /** O quê: chamada tipada de moveCard. Onde: hooks e Board. */
  moveCard(id: Id, input: MoveRequest, key: string): Promise<WithEtag<Card>> { return this.request(`/cards/${encodeURIComponent(id)}/move`, { method: "POST", body: input, idempotencyKey: key }); }
}

/** O quê: gera a Idempotency-Key de uma nova intenção. Onde: Board, uma por ação do usuário. */
export const newIntentKey = (): string => crypto.randomUUID();
