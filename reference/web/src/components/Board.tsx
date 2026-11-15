import { useEffect, useRef, useState } from "react";
import { newIntentKey, BoardClient } from "../api/client";
import { ApiError, problemFrom, type Problem } from "../api/errors";
import type { Card, Column, Id } from "../api/types";
import { moveComplete, movePicked } from "../a11y/announcer";
import type { GrabAction } from "../a11y/keyboard";
import { useCapabilities } from "../hooks/useCapabilities";
import { useBoard } from "../hooks/useBoard";
import { CardDialog } from "./CardDialog";
import { Column as ColumnView } from "./Column";
import { ConflictDialog } from "./ConflictDialog";
import { useLiveRegion } from "./LiveRegion";
import { Toast } from "./Toast";

type Conflict = { mine: { title: string; description: string }; current: Card };

/** O quê: filtra os cards de uma coluna preservando a ordem do servidor. Onde: Board. */
function byColumn(cards: Card[], id: Id): Card[] { return cards.filter((card) => card.column_id === id); }

/** O quê: devolve o foco ao card (por id) depois de re-render. Onde: Board, após mover/editar. */
function focusCard(id: Id): void {
  Array.from(document.querySelectorAll<HTMLElement>("[data-card-id]")).find((element) => element.dataset.cardId === id)?.focus();
}

/**
 * O quê: tela do kanban (discovery, leitura, mover por teclado/menu, edição com 412).
 * Onde: raiz da UI de referência (main.tsx) e testes de comportamento.
 */
export function Board({ client, boardId }: { client: BoardClient; boardId: Id }): React.ReactElement {
  const caps = useCapabilities(client);
  const board = useBoard(client, boardId, caps.capabilities?.capabilities.columns);
  const [grabbed, setGrabbed] = useState<Card | undefined>();
  const [selected, setSelected] = useState<Card | undefined>();
  const [problem, setProblem] = useState<Problem | undefined>();
  const [conflict, setConflict] = useState<Conflict | undefined>();
  const [live, announce] = useLiveRegion();
  const focusAfterLoad = useRef<Id | undefined>(undefined);
  const { data } = board;
  useEffect(() => {
    if (!data || !focusAfterLoad.current) return;
    focusCard(focusAfterLoad.current);
    focusAfterLoad.current = undefined;
  }, [data]);

  if (caps.loading || (!caps.error && board.loading)) return <main aria-busy="true" className="skeleton">Carregando quadro…</main>;
  const failure = caps.error ?? board.error;
  if (failure || !data || !caps.capabilities) {
    return <main className="error"><h1>Não foi possível carregar o quadro</h1><p>{failure?.title ?? "Quadro indisponível"}</p><button onClick={board.reload}>Tentar de novo</button></main>;
  }
  const flags = caps.capabilities.capabilities;
  const readOnly = !flags.write || !flags.columns_mutable;

  /** Envia o move (sem rank) e recarrega; em falha anuncia o rollback. */
  const move = async (card: Card, target: Column): Promise<void> => {
    try {
      await client.moveCard(card.id, { column_id: target.id }, newIntentKey());
      const total = byColumn(data.cards, target.id).length + (card.column_id === target.id ? 0 : 1);
      announce(moveComplete(target.name, total, total));
      focusAfterLoad.current = card.id;
      board.reload();
    } catch (error) {
      setProblem(problemFrom(error));
      announce("O movimento não foi concluído e foi revertido.", "assertive");
    }
  };

  /** Máquina de estados do teclado: pegar, escolher coluna, soltar ou cancelar. */
  const act = (id: Id, action: Exclude<GrabAction, undefined>): void => {
    const card = data.cards.find((item) => item.id === id);
    if (!card) return;
    if (action === "pick") {
      const cards = byColumn(data.cards, card.column_id);
      const column = data.columns.find((item) => item.id === card.column_id);
      setGrabbed(card);
      announce(movePicked(card.title, cards.indexOf(card) + 1, cards.length, column?.name ?? "cards"));
      return;
    }
    if (action === "cancel") { setGrabbed(undefined); announce("Movimento cancelado."); return; }
    if (!grabbed) return;
    if (action === "drop") {
      const column = data.columns.find((item) => item.id === grabbed.column_id);
      const original = data.cards.find((item) => item.id === grabbed.id);
      setGrabbed(undefined);
      if (!column || original?.column_id === column.id) { announce("Movimento cancelado."); return; }
      void move(grabbed, column);
      return;
    }
    const index = data.columns.findIndex((item) => item.id === grabbed.column_id);
    const target = data.columns[index + (action === "next" ? 1 : -1)];
    if (target) { setGrabbed({ ...grabbed, column_id: target.id }); announce(`Destino: ${target.name}.`); }
  };

  /** PATCH com If-Match; 412 abre o diálogo de conflito em vez de sobrescrever. */
  const save = (card: Card, title: string, description: string, etag?: string): void => {
    if (!etag) { setProblem({ type: "about:blank", title: "Versão do card ausente", status: 428, code: "precondition-required" }); return; }
    client.patchCard(card.id, { title, description }, etag).then(() => {
      focusAfterLoad.current = card.id;
      setSelected(undefined);
      setConflict(undefined);
      board.reload();
    }, (error: unknown) => {
      if (error instanceof ApiError && error.isConflict && error.problem.current) {
        setConflict({ mine: { title, description }, current: error.problem.current });
        client.card(card.id).then(() => board.reload(), (reloadError: unknown) => setProblem(problemFrom(reloadError)));
        return;
      }
      setProblem(problemFrom(error));
      announce("A edição não foi concluída e foi revertida.", "assertive");
    });
  };

  const currentEtag = (card: Card): string | undefined => client.etag(`/cards/${encodeURIComponent(card.id)}`) ?? data.etags[card.id];
  const moveById = (id: Id, targetId: Id): void => {
    const card = data.cards.find((item) => item.id === id);
    const target = data.columns.find((item) => item.id === targetId);
    if (card && target) void move(card, target);
  };

  return (
    <main className="board-shell">
      <h1>Quadro</h1>
      {live}
      <section className="board" aria-label="Quadro" role="region">
        {data.columns.map((column) => (
          <ColumnView key={column.id} column={column} cards={byColumn(data.cards, column.id)} columns={data.columns} readOnly={readOnly}
            grabbedId={grabbed?.id} onGrab={act} onMove={moveById} onOpen={setSelected} />
        ))}
      </section>
      {selected && !conflict && <CardDialog card={selected} readOnly={readOnly} onClose={() => setSelected(undefined)} onSave={(title, description) => save(selected, title, description, data.etags[selected.id])} />}
      {conflict && (
        <ConflictDialog mine={conflict.mine} current={conflict.current}
          onUseTheirs={() => { setConflict(undefined); setSelected(undefined); board.reload(); }}
          onKeepMine={() => save(conflict.current, conflict.mine.title, conflict.mine.description, currentEtag(conflict.current))}
          onMerge={(title, description) => save(conflict.current, title, description, currentEtag(conflict.current))} />
      )}
      {problem && <Toast problem={problem} onDismiss={() => setProblem(undefined)} onRetry={board.reload} />}
    </main>
  );
}
