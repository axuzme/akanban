/**
 * Deliberately small BFF example. Configure AKANBAN_UPSTREAM and AKANBAN_SESSION_MODULE
 * (an ES module exporting `lookup(sessionId) -> {accessToken, csrf} | undefined`, backed by
 * your real session store). It refuses to start without both: there is no default session
 * and no default CSRF secret. Clients never see the OAuth access token.
 */
import { createServer } from "node:http";
import { pathToFileURL } from "node:path";
import { resolve } from "node:path";
import { createHandler } from "./app.mjs";

const upstream = process.env.AKANBAN_UPSTREAM;
if (!upstream) throw new Error("AKANBAN_UPSTREAM is required");
const sessionModule = process.env.AKANBAN_SESSION_MODULE;
if (!sessionModule) throw new Error("AKANBAN_SESSION_MODULE is required (fail-closed: no session store, no BFF)");
const sessions = await import(pathToFileURL(resolve(sessionModule)).href);
const handle = createHandler({ upstream, sessions });

createServer((request, response) => {
  handle(request, response).catch((error) => {
    console.error("bff: upstream failure", error instanceof Error ? error.message : error);
    if (!response.headersSent) response.writeHead(502, { "content-type": "application/problem+json" });
    response.end(JSON.stringify({ type: "about:blank", title: "Upstream indisponível", status: 502, code: "bad-gateway" }));
  });
}).listen(Number(process.env.PORT ?? 3001));
