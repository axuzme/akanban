import { grabAction } from "../a11y/keyboard";
import type { GrabAction } from "../a11y/keyboard";
import type { Card as CardType, Column } from "../api/types";
import { MoveMenu } from "./MoveMenu";

type Props = {
  card: CardType; columns: Column[]; readOnly: boolean; grabbed: boolean; position: number; total: number;
  onGrab: (action: Exclude<GrabAction, undefined>) => void; onMove: (columnId: string) => void; onOpen: () => void;
};

/** O quê: card focável que se move por teclado (pegar/setas/soltar/Esc) ou pelo menu. Onde: Column. */
export function Card({ card, columns, readOnly, grabbed, position, total, onGrab, onMove, onOpen }: Props): React.ReactElement {
  const helpId = `card-help-${card.id}`;
  return (
    <div className={`card ${grabbed ? "grabbed" : ""}`} role="listitem" tabIndex={0} data-card-id={card.id}
      aria-describedby={readOnly ? undefined : helpId}
      onKeyDown={(event) => {
        if (event.target !== event.currentTarget || readOnly) return;
        const action = grabAction(event.key, grabbed);
        if (!action) return;
        event.preventDefault();
        onGrab(action);
      }}>
      <span id={helpId} className="sr-only">Pressione Espaço ou Enter para pegar o card. Setas escolhem o destino; Escape cancela.</span>
      <button className="card-title" onClick={onOpen}>{card.title}</button>
      <span className="priority">Prioridade: {card.priority}</span>
      {!readOnly && <MoveMenu columns={columns} current={card.column_id} onMove={onMove} />}
      <span className="sr-only">Posição {position} de {total}</span>
    </div>
  );
}
