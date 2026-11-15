import type { Card } from "./types";

export type FieldError = { pointer: string; detail: string };
export type Problem = { type: string; title: string; status: number; code: string; detail?: string; trace_id?: string; errors?: FieldError[]; current?: Card };

/** O quê: erro HTTP tipado que carrega o corpo RFC 9457. Onde: lançado por BoardClient.request e tratado em Board. */
export class ApiError extends Error {
  constructor(public readonly status: number, public readonly problem: Problem, public readonly retryAfter?: number) {
    super(problem.detail ?? problem.title);
    this.name = "ApiError";
  }

  /** O quê: indica 412 version-conflict. Onde: Board decide abrir o diálogo de conflito. */
  get isConflict(): boolean { return this.status === 412 && this.problem.code === "version-conflict"; }
}

/** O quê: valida estruturalmente um corpo problem+json, com fallback genérico. Onde: BoardClient.request em respostas não-2xx. */
export const asProblem = (value: unknown, status: number): Problem => {
  if (typeof value === "object" && value !== null && "title" in value && "code" in value) return value as Problem;
  return { type: "about:blank", title: "Erro na comunicação", status, code: "internal" };
};

/** O quê: converte qualquer erro capturado em Problem exibível. Onde: Board e Toast, nos catch das mutações. */
export const problemFrom = (error: unknown): Problem =>
  error instanceof ApiError ? error.problem : { type: "about:blank", title: "Erro inesperado", status: 500, code: "internal" };
