/** Testes do BFF de exemplo (node:test). Onde: `npm run test:bff`. */
import test from "node:test";
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { createHandler, createMemorySessionStore } from "./app.mjs";

/** O quê: sobe o handler numa porta efêmera com upstream fake. Onde: todos os testes. */
async function boot(sessions) {
  const calls = [];
  const fakeFetch = async (url, init) => { calls.push({ url: String(url), auth: init.headers.authorization }); return new Response("{}", { status: 200 }); };
  const handle = createHandler({ upstream: "http://upstream.invalid", sessions, fetchImpl: fakeFetch });
  const server = createServer((q, s) => { handle(q, s).catch(() => { s.writeHead(502); s.end(); }); });
  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  return { base: "http://127.0.0.1:" + server.address().port, calls, close: () => { server.close(); server.closeAllConnections(); } };
}

/** O quê: chamada ao BFF com cookie/headers opcionais. Onde: todos os testes. */
const call = (b, method, cookie, headers = {}) =>
  fetch(b.base + "/akanban/v1/boards", { method, headers: { ...(cookie ? { cookie } : {}), ...headers }, body: method === "GET" ? undefined : "{}" });

test("fail-closed na construção sem sessões ou upstream", () => {
  assert.throws(() => createHandler({ upstream: "http://x" }));
  assert.throws(() => createHandler({ sessions: createMemorySessionStore() }));
});

test("cookie forjado (só presença) é negado e não chega ao upstream", async () => {
  const b = await boot(createMemorySessionStore());
  assert.equal((await call(b, "GET", "akanban_session=forjado")).status, 401);
  assert.equal((await call(b, "POST", "akanban_session=forjado", { "x-csrf-token": "" })).status, 401);
  assert.equal((await call(b, "GET", undefined)).status, 401);
  assert.equal(b.calls.length, 0); b.close();
});

test("mutação sem token CSRF ou com token errado é 403, mesmo sem env configurada", async () => {
  const store = createMemorySessionStore(); const s = store.create("tok-A");
  const b = await boot(store);
  const base = "akanban_session=" + s.id + "; akanban_csrf=" + s.csrf;
  assert.equal((await call(b, "POST", base)).status, 403);
  assert.equal((await call(b, "POST", base, { "x-csrf-token": "errado" })).status, 403);
  assert.equal((await call(b, "POST", "akanban_session=" + s.id, { "x-csrf-token": s.csrf })).status, 403, "sem cookie double-submit");
  assert.equal(b.calls.length, 0); b.close();
});

test("CSRF é por sessão: token da sessão B não vale na sessão A", async () => {
  const store = createMemorySessionStore(); const a = store.create("A"); const c = store.create("B");
  const b = await boot(store);
  assert.equal((await call(b, "DELETE", "akanban_session=" + a.id + "; akanban_csrf=" + c.csrf, { "x-csrf-token": c.csrf })).status, 403);
  b.close();
});

test("sessão válida + CSRF correto passa e usa o token da própria sessão", async () => {
  const store = createMemorySessionStore(); const s = store.create("tok-A");
  const b = await boot(store);
  assert.equal((await call(b, "GET", "akanban_session=" + s.id)).status, 200);
  assert.equal((await call(b, "PATCH", "akanban_session=" + s.id + "; akanban_csrf=" + s.csrf, { "x-csrf-token": s.csrf })).status, 200);
  assert.deepEqual(b.calls.map((c) => c.auth), ["Bearer tok-A", "Bearer tok-A"]);
  store.destroy(s.id);
  assert.equal((await call(b, "GET", "akanban_session=" + s.id)).status, 401, "sessão destruída");
  b.close();
});
