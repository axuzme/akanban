import type { Card, Id } from "../api/types";
import type { Column } from "../api/types";

export type BoardState = { cards: Record<Id, Card>; columns: Record<Id, Column>; cardsByColumn: Record<Id, Id[]>; etags: Record<Id, string>; pending: Set<Id> };

/** O quê: estado normalizado vazio. Onde: ponto de partida de reducers e testes. */
export const emptyState = (): BoardState => ({ cards: {}, columns: {}, cardsByColumn: {}, etags: {}, pending: new Set() });

/** O quê: insere/atualiza um card (e troca de coluna) sem tocar em rank. Onde: reconciliação com a resposta do servidor. */
export const upsertCard = (state: BoardState, card: Card, etag?: string): BoardState => {
  const old = state.cards[card.id];
  const lists = { ...state.cardsByColumn };
  if (old && old.column_id !== card.column_id) lists[old.column_id] = (lists[old.column_id] ?? []).filter((id) => id !== card.id);
  const current = lists[card.column_id] ?? [];
  lists[card.column_id] = current.includes(card.id) ? current : [...current, card.id];
  return { ...state, cards: { ...state.cards, [card.id]: card }, cardsByColumn: lists, etags: etag ? { ...state.etags, [card.id]: etag } : state.etags };
};

/** O quê: remove um card do cache normalizado. Onde: confirmação de DELETE e rollback de criação. */
export const removeCard = (state: BoardState, id: Id): BoardState => {
  const card = state.cards[id];
  if (!card) return state;
  const cards = Object.fromEntries(Object.entries(state.cards).filter(([key]) => key !== id));
  return { ...state, cards, cardsByColumn: { ...state.cardsByColumn, [card.column_id]: (state.cardsByColumn[card.column_id] ?? []).filter((entry) => entry !== id) } };
};

/** Serialises writes per resource, while distinct cards remain responsive. */
export class MutationQueue {
  private tails = new Map<string, Promise<void>>();

  /** O quê: enfileira a operação atrás da anterior do mesmo recurso (uma em voo). Onde: mutações de card. */
  enqueue<T>(resource: string, operation: () => Promise<T>): Promise<T> {
    // `prior` é sempre a cauda do recurso, que nunca rejeita (abaixo); o erro da operação chega ao
    // chamador pelo `task` devolvido, não é engolido: a cauda só serializa a ordem.
    const prior = this.tails.get(resource) ?? Promise.resolve();
    const task = prior.then(operation);
    this.tails.set(resource, task.then(() => undefined, () => undefined));
    return task;
  }
}
