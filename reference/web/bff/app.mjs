/**
 * Núcleo do BFF de exemplo: proxy autenticado para /akanban/v1. O token OAuth vive só
 * no servidor, dentro do registro de sessão; o cliente nunca o vê.
 */
import { randomBytes, timingSafeEqual } from "node:crypto";

const UNSAFE = new Set(["POST", "PUT", "PATCH", "DELETE"]);

/**
 * O quê: lê um cookie pelo nome. Onde: validação de sessão e de CSRF em createHandler.
 */
export function readCookie(header, name) {
  for (const part of (header ?? "").split(";")) {
    const i = part.indexOf("=");
    if (i > 0 && part.slice(0, i).trim() === name) return part.slice(i + 1).trim();
  }
  return undefined;
}

/**
 * O quê: comparação em tempo constante de dois segredos textuais. Onde: checagem de CSRF.
 */
export function safeEqual(a, b) {
  if (typeof a !== "string" || typeof b !== "string" || a.length === 0) return false;
  const x = Buffer.from(a); const y = Buffer.from(b);
  return x.length === y.length && timingSafeEqual(x, y);
}

/**
 * O quê: store de sessões em memória (exemplo). Cada sessão guarda o token de acesso e um
 * token CSRF próprio, ambos gerados por CSPRNG. Onde: testes e como modelo para um store real.
 */
export function createMemorySessionStore() {
  const sessions = new Map();
  return {
    create(accessToken) {
      const id = randomBytes(32).toString("base64url");
      const csrf = randomBytes(32).toString("base64url");
      sessions.set(id, { accessToken, csrf });
      return { id, csrf };
    },
    lookup(id) { return sessions.get(id); },
    destroy(id) { sessions.delete(id); },
  };
}

/**
 * O quê: monta o handler HTTP do BFF. `sessions.lookup(id)` deve devolver
 * `{accessToken, csrf}` ou undefined (validação real, não presença de cookie).
 * Falha fechado: sem upstream ou sem lookup, recusa a construção. Onde: index.mjs e testes.
 */
export function createHandler({ upstream, sessions, fetchImpl = fetch }) {
  if (!upstream) throw new Error("AKANBAN_UPSTREAM is required");
  if (!sessions || typeof sessions.lookup !== "function") throw new Error("a session store with lookup() is required");
  return async function handle(request, response) {
    const deny = (status) => { response.writeHead(status); response.end(); };
    if (!request.url?.startsWith("/akanban/v1/")) return deny(401);
    const sid = readCookie(request.headers.cookie, "akanban_session");
    const session = sid ? await sessions.lookup(sid) : undefined;
    if (!session?.accessToken || !session.csrf) return deny(401);
    if (UNSAFE.has(request.method ?? "")) {
      const header = request.headers["x-csrf-token"];
      const cookie = readCookie(request.headers.cookie, "akanban_csrf");
      if (!safeEqual(header, session.csrf) || !safeEqual(cookie, session.csrf)) return deny(403);
    }
    const target = new URL(request.url, upstream);
    const body = ["GET", "HEAD"].includes(request.method ?? "") ? undefined : request;
    const proxied = await fetchImpl(target, {
      method: request.method, body, duplex: body ? "half" : undefined,
      headers: {
        accept: request.headers.accept ?? "application/json",
        "content-type": request.headers["content-type"] ?? "application/json",
        authorization: "Bearer " + session.accessToken,
        ...(request.headers["if-match"] ? { "if-match": request.headers["if-match"] } : {}),
        ...(request.headers["idempotency-key"] ? { "idempotency-key": request.headers["idempotency-key"] } : {}),
      },
    });
    response.writeHead(proxied.status, { "content-type": proxied.headers.get("content-type") ?? "application/json", "content-security-policy": "default-src 'self'; script-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'" });
    response.end(Buffer.from(await proxied.arrayBuffer()));
  };
}
