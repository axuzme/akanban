import type { Column, Id } from "../api/types";

/** O quê: alternativa sem arrasto (WCAG 2.5.7) para mover o card de coluna. Onde: Card, quando o board é gravável. */
export function MoveMenu({ columns, current, onMove }: { columns: Column[]; current: Id; onMove: (columnId: Id) => void }): React.ReactElement {
  return (
    <label className="move-menu">Mover para…
      <select aria-label="Mover para coluna" value={current} onChange={(event) => onMove(event.target.value)}>
        {columns.map((column) => <option key={column.id} value={column.id}>{column.name}</option>)}
      </select>
    </label>
  );
}
