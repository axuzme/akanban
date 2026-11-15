export type GrabAction = "pick" | "drop" | "cancel" | "previous" | "next" | undefined;

/** O quê: traduz uma tecla em ação do protocolo pegar/mover/soltar. Onde: Card.onKeyDown. */
export const grabAction = (key: string, grabbed: boolean): GrabAction => {
  if (key === "Escape" && grabbed) return "cancel";
  if (key === " " || key === "Enter") return grabbed ? "drop" : "pick";
  if (grabbed && (key === "ArrowUp" || key === "ArrowLeft")) return "previous";
  if (grabbed && (key === "ArrowDown" || key === "ArrowRight")) return "next";
  return undefined;
};
