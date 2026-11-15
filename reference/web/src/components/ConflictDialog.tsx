import { useEffect, useRef } from "react";
import type { Card } from "../api/types";

type Props = {
  mine: { title: string; description: string }; current: Card;
  onKeepMine: () => void; onUseTheirs: () => void; onMerge: (title: string, description: string) => void;
};

/** O quê: diálogo do 412 com diferença por campo; nunca sobrescreve em silêncio. Onde: Board, após version-conflict. */
export function ConflictDialog({ mine, current, onKeepMine, onUseTheirs, onMerge }: Props): React.ReactElement {
  const firstRef = useRef<HTMLButtonElement>(null);
  useEffect(() => { firstRef.current?.focus(); }, []);
  return (
    <div className="dialog-backdrop">
      <section className="dialog" role="dialog" aria-modal="true" aria-labelledby="conflict-title" onKeyDown={(event) => { if (event.key === "Escape") onUseTheirs(); }}>
        <h2 id="conflict-title">Alguém alterou este card</h2>
        <p>Revise as diferenças antes de salvar. Nenhuma alteração será sobrescrita em silêncio.</p>
        <dl>
          <dt>Título atual</dt><dd>{current.title}</dd>
          <dt>Seu título</dt><dd>{mine.title}</dd>
          <dt>Descrição atual</dt><dd>{current.description ?? "—"}</dd>
          <dt>Sua descrição</dt><dd>{mine.description || "—"}</dd>
        </dl>
        <div className="dialog-actions">
          <button ref={firstRef} onClick={onKeepMine}>Manter o meu</button>
          <button onClick={onUseTheirs}>Usar o deles</button>
          <button onClick={() => onMerge(mine.title, current.description ?? "")}>Mesclar título</button>
          <button onClick={() => onMerge(current.title, mine.description)}>Mesclar descrição</button>
        </div>
      </section>
    </div>
  );
}
