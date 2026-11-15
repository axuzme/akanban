import { useEffect, useRef, useState } from "react";
import type { Card } from "../api/types";

/** O quê: diálogo modal de edição; foco entra, Esc fecha e o foco retorna ao gatilho. Onde: Board, ao abrir um card. */
export function CardDialog({ card, readOnly, onSave, onClose }: { card: Card; readOnly: boolean; onSave: (title: string, description: string) => void; onClose: () => void }): React.ReactElement {
  const closeRef = useRef<HTMLButtonElement>(null);
  const [title, setTitle] = useState(card.title);
  const [description, setDescription] = useState(card.description ?? "");
  useEffect(() => {
    const trigger = document.activeElement instanceof HTMLElement ? document.activeElement : undefined;
    closeRef.current?.focus();
    return () => { trigger?.focus(); };
  }, []);
  return (
    <div className="dialog-backdrop" role="presentation" onMouseDown={(event) => { if (event.currentTarget === event.target) onClose(); }}>
      <section className="dialog" role="dialog" aria-modal="true" aria-labelledby="dialog-title" onKeyDown={(event) => { if (event.key === "Escape") onClose(); }}>
        <button ref={closeRef} className="close" aria-label="Fechar" onClick={onClose}>×</button>
        <h2 id="dialog-title">Editar card</h2>
        <label>Título<input value={title} disabled={readOnly} onChange={(event) => setTitle(event.target.value)} /></label>
        <label>Descrição<textarea value={description} disabled={readOnly} onChange={(event) => setDescription(event.target.value)} /></label>
        {!readOnly && <button onClick={() => onSave(title.trim(), description)}>Salvar</button>}
      </section>
    </div>
  );
}
