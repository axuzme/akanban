/**
 * Deliberately small BFF example. Configure AKANBAN_UPSTREAM and inject the OAuth
 * access token server-side (session lookup omitted here); clients never see it.
 */
import { createServer } from "node:http";

const upstream = process.env.AKANBAN_UPSTREAM;
if (!upstream) throw new Error("AKANBAN_UPSTREAM is required");
/** O quê: proxy autenticado para /akanban/v1 (injeta o token no servidor). Onde: ponto de entrada do BFF de exemplo. */
async function handle(request, response) {
  if (!request.url?.startsWith("/akanban/v1/") || !request.headers.cookie?.includes("akanban_session=")) { response.writeHead(401); response.end(); return; }
  if (["POST", "PATCH", "DELETE"].includes(request.method ?? "") && request.headers["x-csrf-token"] !== process.env.AKANBAN_CSRF_TOKEN) { response.writeHead(403); response.end(); return; }
  const target = new URL(request.url, upstream); const body = ["GET", "HEAD"].includes(request.method ?? "") ? undefined : request;
  const proxied = await fetch(target, { method: request.method, body, duplex: body ? "half" : undefined, headers: { accept: request.headers.accept ?? "application/json", "content-type": request.headers["content-type"] ?? "application/json", authorization: `Bearer ${process.env.AKANBAN_ACCESS_TOKEN ?? ""}`, ...(request.headers["if-match"] ? { "if-match": request.headers["if-match"] } : {}), ...(request.headers["idempotency-key"] ? { "idempotency-key": request.headers["idempotency-key"] } : {}) } });
  response.writeHead(proxied.status, { "content-type": proxied.headers.get("content-type") ?? "application/json", "content-security-policy": "default-src 'self'; script-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'" });
  response.end(Buffer.from(await proxied.arrayBuffer()));
}

createServer((request, response) => {
  handle(request, response).catch((error) => {
    console.error("bff: upstream failure", error instanceof Error ? error.message : error);
    if (!response.headersSent) response.writeHead(502, { "content-type": "application/problem+json" });
    response.end(JSON.stringify({ type: "about:blank", title: "Upstream indisponível", status: 502, code: "bad-gateway" }));
  });
}).listen(Number(process.env.PORT ?? 3001));
