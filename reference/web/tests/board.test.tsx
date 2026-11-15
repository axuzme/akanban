import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { axe } from "vitest-axe";
import { describe, expect, it } from "vitest";
import { BoardClient } from "../src/api/client";
import { Board } from "../src/components/Board";
import { cards, capabilities, fakeFetch, json } from "./fakeServer";

const conflictProblem = { type: "urn:akanban:problem:version-conflict", title: "Conflito de versão", status: 412, code: "version-conflict", current: { ...cards[0], title: "Título do outro", description: "do outro", version: "2" } };

/** Renderiza o Board contra o fetch falso e espera o primeiro card aparecer. */
async function mount(caps = capabilities(), extra?: Parameters<typeof fakeFetch>[1]) {
  const server = fakeFetch(caps, extra);
  const view = render(<Board client={new BoardClient("/akanban/v1", server.fetcher)} boardId="b" />);
  await screen.findByText("Ler contrato");
  return { ...server, view };
}

/** Aguarda microtasks/efeitos pendentes (anúncios usam queueMicrotask). */
const settle = (): Promise<void> => new Promise((resolve) => { setTimeout(resolve, 20); });

describe("mover card pelo teclado", () => {
  it("pega, escolhe a coluna, solta, anuncia e envia move sem rank", async () => {
    const { calls } = await mount(capabilities(), (call) => (call.method === "POST" ? json({ ...cards[0], column_id: "doing" }) : undefined));
    const item = screen.getByText("Ler contrato").closest<HTMLElement>("[data-card-id]");
    expect(item).not.toBeNull();
    item?.focus();
    fireEvent.keyDown(item as HTMLElement, { key: " " });
    expect(await screen.findByText("Card Ler contrato pego. Posição 1 de 1 em A fazer.")).toBeInTheDocument();
    fireEvent.keyDown(item as HTMLElement, { key: "ArrowRight" });
    expect(await screen.findByText("Destino: Fazendo.")).toBeInTheDocument();
    fireEvent.keyDown(item as HTMLElement, { key: "Enter" });
    await waitFor(() => expect(calls.some((call) => call.method === "POST")).toBe(true));
    const post = calls.find((call) => call.method === "POST");
    expect(post?.path).toBe("/akanban/v1/cards/a/move");
    expect(post?.body).toEqual({ column_id: "doing" });
    expect(post?.headers.get("Idempotency-Key")).toMatch(/^[0-9a-f-]{36}$/);
    expect(await screen.findByText(/^Movido para Fazendo/)).toBeInTheDocument();
  });

  it("Escape cancela sem chamar o servidor", async () => {
    const { calls } = await mount();
    const item = screen.getByText("Ler contrato").closest<HTMLElement>("[data-card-id]") as HTMLElement;
    fireEvent.keyDown(item, { key: " " });
    fireEvent.keyDown(item, { key: "Escape" });
    expect(await screen.findByText("Movimento cancelado.")).toBeInTheDocument();
    expect(calls.some((call) => call.method === "POST")).toBe(false);
  });

  it("Enter no título do card abre o diálogo e não pega o card", async () => {
    await mount();
    fireEvent.keyDown(screen.getByRole("button", { name: "Ler contrato" }), { key: "Enter" });
    await settle();
    expect(screen.queryByText(/pego\./)).toBeNull();
  });

  it("o menu Mover para é a alternativa sem arrasto", async () => {
    const { calls } = await mount(capabilities(), (call) => (call.method === "POST" ? json({ ...cards[0], column_id: "doing" }) : undefined));
    const select = within(screen.getByText("Ler contrato").closest<HTMLElement>("[data-card-id]") as HTMLElement).getByRole("combobox", { name: "Mover para coluna" });
    fireEvent.change(select, { target: { value: "doing" } });
    await waitFor(() => expect(calls.find((call) => call.method === "POST")?.body).toEqual({ column_id: "doing" }));
  });
});

describe("conflito 412", () => {
  it("abre o diálogo com a diferença e reenvia sobre a versão atual ao manter o meu", async () => {
    let patches = 0;
    const { calls } = await mount(capabilities(), (call) => {
      if (call.method !== "PATCH") return undefined;
      patches += 1;
      return patches === 1 ? json(conflictProblem, { status: 412 }) : json({ ...cards[0], title: "Meu título", version: "3" }, { etag: '"v3"' });
    });
    fireEvent.click(screen.getByRole("button", { name: "Ler contrato" }));
    fireEvent.change(await screen.findByLabelText("Título"), { target: { value: "Meu título" } });
    fireEvent.click(screen.getByRole("button", { name: "Salvar" }));
    const dialog = await screen.findByRole("dialog", { name: "Alguém alterou este card" });
    expect(within(dialog).getByText("Título do outro")).toBeInTheDocument();
    expect(within(dialog).getByText("Meu título")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Manter o meu" }));
    await waitFor(() => expect(calls.filter((call) => call.method === "PATCH")).toHaveLength(2));
    const second = calls.filter((call) => call.method === "PATCH")[1];
    expect(second?.headers.get("If-Match")).toBe('"v-a"');
    expect(second?.body).toEqual({ title: "Meu título", description: "texto" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});

describe("board somente leitura", () => {
  it.each([
    ["write=false", { write: false }],
    ["columns_mutable=false", { columns_mutable: false }],
  ])("%s esconde controles de edição", async (_name, flags) => {
    const { calls } = await mount(capabilities(flags));
    expect(screen.queryByRole("combobox", { name: "Mover para coluna" })).toBeNull();
    const item = screen.getByText("Ler contrato").closest<HTMLElement>("[data-card-id]") as HTMLElement;
    expect(item).not.toHaveAttribute("aria-describedby");
    fireEvent.keyDown(item, { key: " " });
    await settle();
    expect(screen.queryByText(/pego\./)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Ler contrato" }));
    expect(await screen.findByLabelText("Título")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Salvar" })).toBeNull();
    expect(calls.some((call) => call.method !== "GET")).toBe(false);
  });
});

describe("acessibilidade (axe)", () => {
  it("quadro carregado, diálogo de card e diálogo de conflito sem violações", async () => {
    const { view } = await mount(capabilities(), (call) => (call.method === "PATCH" ? json(conflictProblem, { status: 412 }) : undefined));
    expect(await axe(view.container)).toHaveNoViolations();
    fireEvent.click(screen.getByRole("button", { name: "Ler contrato" }));
    await screen.findByRole("dialog", { name: "Editar card" });
    expect(await axe(document.body)).toHaveNoViolations();
    fireEvent.click(screen.getByRole("button", { name: "Salvar" }));
    await screen.findByRole("dialog", { name: "Alguém alterou este card" });
    expect(await axe(document.body)).toHaveNoViolations();
  });

  it("estado de erro e estado de carregamento sem violações", async () => {
    const failing = () => json({ type: "about:blank", title: "Indisponível", status: 503, code: "unavailable" }, { status: 503 });
    const server = fakeFetch(capabilities(), failing);
    const view = render(<Board client={new BoardClient("/akanban/v1", server.fetcher)} boardId="b" />);
    expect(await axe(view.container)).toHaveNoViolations();
    await screen.findByText("Não foi possível carregar o quadro");
    expect(await axe(view.container)).toHaveNoViolations();
  });

  it("coluna vazia e modo somente leitura sem violações", async () => {
    const { view } = await mount(capabilities({ write: false }));
    expect(await axe(view.container)).toHaveNoViolations();
  });
});
