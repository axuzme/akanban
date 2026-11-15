import type { Card as CardType, Column as ColumnType } from "../api/types";
import type { GrabAction } from "../a11y/keyboard";
import { Card } from "./Card";

type Props = {
  column: ColumnType; cards: CardType[]; columns: ColumnType[]; readOnly: boolean; grabbedId?: string;
  onGrab: (id: string, action: Exclude<GrabAction, undefined>) => void; onMove: (id: string, columnId: string) => void; onOpen: (card: CardType) => void;
};

/** O quê: coluna com nome acessível, contagem e lista de cards (ou estado vazio com texto). Onde: Board. */
export function Column({ column, cards, columns, readOnly, grabbedId, onGrab, onMove, onOpen }: Props): React.ReactElement {
  return (
    <section className="column" role="group" aria-label={`${column.name}, ${cards.length} cards`}>
      <h2>{column.name} <span aria-hidden="true">({cards.length})</span></h2>
      <div role="list" className="card-list">
        {cards.length === 0
          ? <p className="empty">Nenhum card nesta coluna.</p>
          : cards.map((card, index) => (
            <Card key={card.id} card={card} columns={columns} readOnly={readOnly} grabbed={grabbedId === card.id} position={index + 1} total={cards.length}
              onGrab={(action) => onGrab(card.id, action)} onMove={(columnId) => onMove(card.id, columnId)} onOpen={() => onOpen(card)} />
          ))}
      </div>
    </section>
  );
}
