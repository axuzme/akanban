import type { Problem } from "../api/errors";

/** O quê: aviso de erro com trace_id copiável e retry. Onde: Board, quando uma mutação falha. */
export function Toast({ problem, onRetry, onDismiss }: { problem: Problem; onRetry?: () => void; onDismiss: () => void }): React.ReactElement {
  const traceId = problem.trace_id;
  return (
    <aside className="toast" role="alert">
      <strong>{problem.title}</strong>
      <p>{problem.detail ?? "A alteração não foi concluída."}</p>
      {traceId && <button onClick={() => { void navigator.clipboard.writeText(traceId); }}>Copiar detalhes</button>}
      {onRetry && <button onClick={onRetry}>Tentar de novo</button>}
      <button aria-label="Fechar aviso" onClick={onDismiss}>×</button>
    </aside>
  );
}
