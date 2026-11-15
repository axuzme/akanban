#!/usr/bin/env node
// Gera spec/test-vectors/webhook-signature.json (HMAC-SHA256 hex de t + "." + body). Determinístico.
import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';

const root = path.resolve(path.dirname(new URL(import.meta.url).pathname), '..');
const SECRET = 'whsec_test_0123456789abcdef0123456789abcdef';
const OLD = 'whsec_test_old_fedcba9876543210fedcba98765432';
const T = 1763121600; // 2025-11-14T12:00:00Z
const BODY = '{"specversion":"1.0","id":"evt_0001","source":"https://akanban.example.test/akanban/v1/workspaces/ws_1","type":"akanban.v1.card.created","time":"2025-11-14T12:00:00Z","subject":"card_1","datacontenttype":"application/json","akanbanworkspace":"ws_1","akanbanseq":7,"data":{"resource":"card","id":"card_1","version":1,"prior_version":null,"changed_fields":[],"board_id":"b_1","snapshot":null}}';
// O quê: HMAC-SHA256 em hex de t + "." + body. Onde: todos os vetores.
const sig = (secret, t, body) => crypto.createHmac('sha256', secret).update(String(t) + '.' + body).digest('hex');
const hdr = (t, ...v1) => 't=' + t + v1.map((v) => ',v1=' + v).join('');
const good = sig(SECRET, T, BODY);
const old = sig(OLD, T, BODY);
const wrong = sig('segredo-errado-0123456789abcdef0123456789', T, BODY);
const tampered = BODY.replace('"akanbanseq":7', '"akanbanseq":8');
const mk = (name, description, o) => ({ name, description, secret: SECRET, t: T, body: BODY, tolerance_seconds: 300, now: T + 5, ...o });
const vectors = [
  mk('valid', 'Assinatura correta, relógio dentro da tolerância.', { header: hdr(T, good), expected: { valid: true, reason: 'ok' } }),
  mk('valid_at_tolerance_boundary', '|now - t| == 300 ainda é aceito (rejeita apenas > 300).', { now: T + 300, header: hdr(T, good), expected: { valid: true, reason: 'ok' } }),
  mk('valid_clock_slightly_behind', 'now anterior a t em 299s (relógio do receptor atrasado) é aceito.', { now: T - 299, header: hdr(T, good), expected: { valid: true, reason: 'ok' } }),
  mk('clock_too_late', 'Replay: now - t = 301 > 300.', { now: T + 301, header: hdr(T, good), expected: { valid: false, reason: 'timestamp_out_of_tolerance' } }),
  mk('clock_too_early', 't no futuro: t - now = 301 > 300.', { now: T - 301, header: hdr(T, good), expected: { valid: false, reason: 'timestamp_out_of_tolerance' } }),
  mk('tampered_body', 'Assinatura de outro corpo (akanbanseq adulterado).', { body: tampered, header: hdr(T, good), expected: { valid: false, reason: 'signature_mismatch' } }),
  mk('wrong_secret', 'Assinatura calculada com outro segredo.', { header: hdr(T, wrong), expected: { valid: false, reason: 'signature_mismatch' } }),
  mk('tampered_timestamp', 'Header com t alterado sem recalcular v1 (t=T+1, now acompanha).', { now: T + 6, header: hdr(T + 1, good), expected: { valid: false, reason: 'signature_mismatch' } }),
  mk('rotation_two_v1_new_secret_verifies', 'Rotação: duas v1 (nova, antiga); receptor já com o segredo novo.', { header: hdr(T, good, old), expected: { valid: true, reason: 'ok' } }),
  mk('rotation_two_v1_old_secret_verifies', 'Rotação: duas v1 (nova, antiga); receptor ainda com o segredo antigo.', { secret: OLD, header: hdr(T, good, old), expected: { valid: true, reason: 'ok' } }),
  mk('rotation_two_v1_order_independent', 'Ordem das v1 não importa (antiga primeiro).', { header: hdr(T, old, good), expected: { valid: true, reason: 'ok' } }),
  mk('rotation_two_v1_none_match', 'Duas v1, nenhuma casa com o segredo do receptor.', { header: hdr(T, wrong, old), expected: { valid: false, reason: 'signature_mismatch' } }),
  mk('malformed_no_v1', 'Header sem v1.', { header: 't=' + T, expected: { valid: false, reason: 'malformed_header' } }),
  mk('malformed_no_t', 'Header sem t.', { header: 'v1=' + good, expected: { valid: false, reason: 'malformed_header' } }),
  mk('malformed_non_hex', 'v1 não hexadecimal.', { header: hdr(T, 'zz' + good.slice(2)), expected: { valid: false, reason: 'malformed_header' } }),
  mk('malformed_empty', 'Header vazio.', { header: '', expected: { valid: false, reason: 'malformed_header' } }),
];
vectors.forEach((v) => { v.signed_payload_sha256 = crypto.createHash('sha256').update(String(v.t) + '.' + v.body).digest('hex'); });
const doc = {
  description: 'Vetores de assinatura de webhook do akanban. v1 = hex(HMAC-SHA256(secret, t + "." + raw_body)); aceitar se existir ALGUMA v1 que case (comparação em tempo constante) e |now - t| <= tolerance_seconds. Segredos e dados são fictícios.',
  algorithm: 'HMAC-SHA256', header_format: 't=<unix_seconds>,v1=<hex>[,v1=<hex>]', reasons: ['ok', 'timestamp_out_of_tolerance', 'signature_mismatch', 'malformed_header'],
  precedence: 'malformed_header > timestamp_out_of_tolerance > signature_mismatch',
  secrets: { current: SECRET, previous: OLD }, vectors,
};
fs.writeFileSync(path.join(root, 'spec/test-vectors/webhook-signature.json'), JSON.stringify(doc, null, 2) + '\n');
console.log(vectors.length + ' vetores');
