export type Announce = (message: string, urgency?: "polite" | "assertive") => void;

/** O quê: texto anunciado ao pegar um card. Onde: Board.act("pick"). */
export const movePicked = (title: string, position: number, total: number, column: string): string => `Card ${title} pego. Posição ${position} de ${total} em ${column}.`;

/** O quê: texto anunciado ao concluir o movimento. Onde: Board.move após sucesso. */
export const moveComplete = (column: string, position: number, total: number): string => `Movido para ${column}, posição ${position} de ${total}.`;
