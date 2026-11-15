import { useCallback, useEffect, useState } from "react";
import { BoardClient } from "../api/client";
import { problemFrom } from "../api/errors";
import type { Problem } from "../api/errors";
import type { Card, Column, Id } from "../api/types";

export type BoardData = { columns: Column[]; cards: Card[]; etags: Record<Id, string> };
type State = { data?: BoardData; error?: Problem; loading: boolean };

/** O quê: busca colunas e cards (rank vem do servidor) e os ETags. Onde: useBoard.load. */
async function fetchBoard(client: BoardClient, boardId: Id, columnsEnabled: boolean): Promise<BoardData> {
  const listed = columnsEnabled ? await client.columns(boardId) : undefined;
  const cards = listed
    ? (await Promise.all(listed.data.items.map((column) => client.cards(boardId, column.id)))).flatMap((page) => page.data.items)
    : (await client.cards(boardId)).data.items;
  const columns = listed?.data.items ?? [{ id: cards[0]?.column_id ?? "implicit", version: "implicit", board_id: boardId, name: "Cards", rank: "", category: "other", implicit: true }];
  const etags: Record<Id, string> = {};
  for (const card of cards) etags[card.id] = (await client.card(card.id)).etag ?? "";
  return { columns, cards, etags };
}

/** O quê: carrega o board (só após o discovery: columnsEnabled indefinido = aguarda) e expõe reload sem desmontar a tela. Onde: Board. */
export function useBoard(client: BoardClient, boardId: Id, columnsEnabled: boolean | undefined): State & { reload: () => void } {
  const [revision, setRevision] = useState(0);
  const [state, setState] = useState<State>({ loading: true });
  const reload = useCallback(() => setRevision((value) => value + 1), []);
  useEffect(() => {
    if (columnsEnabled === undefined) return undefined;
    let active = true;
    setState((previous) => ({ data: previous.data, loading: previous.data === undefined }));
    fetchBoard(client, boardId, columnsEnabled).then(
      (data) => { if (active) setState({ loading: false, data }); },
      (error: unknown) => { if (active) setState({ loading: false, error: problemFrom(error) }); },
    );
    return () => { active = false; };
  }, [boardId, client, columnsEnabled, revision]);
  return { ...state, reload };
}
