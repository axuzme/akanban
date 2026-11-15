#!/usr/bin/env node
// Valida cada examples/*.json contra o JSON Schema 2020-12 correspondente em spec/schemas.
// Uso: AKANBAN_TOOLS=<dir com node_modules contendo ajv e ajv-formats> node scripts/validate-examples.mjs
// (sem AKANBAN_TOOLS usa ./node_modules; instale com: npm i --no-save ajv@8 ajv-formats@3 em um dir temporário.)
// Convenção: examples/<schema>[.<variante>].json valida contra <schema>.json; exceções em SPECIAL.
import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';

const root = path.resolve(path.dirname(new URL(import.meta.url).pathname), '..');
const req = createRequire(path.join(process.env.AKANBAN_TOOLS || process.cwd(), 'x.js'));
const Ajv2020 = req('ajv/dist/2020.js');
const addFormats = req('ajv-formats');

const SPECIAL = { event: 'cloudevent-envelope', 'changes-response': 'changes-page' };
const ajv = new Ajv2020({ strict: false, allErrors: true });
addFormats(ajv);
const schemaDir = path.join(root, 'spec/schemas');
for (const f of fs.readdirSync(schemaDir).filter((n) => n.endsWith('.json'))) {
  ajv.addSchema(JSON.parse(fs.readFileSync(path.join(schemaDir, f), 'utf8')));
}
const BASE = 'https://akanban.dev/schemas/v1/';
const get = (n) => {
  const v = ajv.getSchema(BASE + n + '.json');
  if (!v) throw new Error('schema ausente: ' + n);
  return v;
};

// O quê: valida um valor contra o schema `name`; devolve lista de erros. Onde: laço principal.
function check(name, value) {
  const v = get(name);
  return v(value) ? [] : v.errors.map((e) => (e.instancePath || '/') + ' ' + e.message);
}

// O quê: validação do board-full (cada coleção contra o seu schema). Onde: caso especial abaixo.
function checkBoardFull(doc) {
  const map = { board: 'board', columns: 'column', labels: 'label', custom_fields: 'custom-field', principals: 'principal', cards: 'card', checklists: 'checklist', checklist_items: 'checklist-item', comments: 'comment', attachments: 'attachment', dependencies: 'dependency' };
  const errs = [];
  for (const [k, s] of Object.entries(map)) {
    const items = Array.isArray(doc[k]) ? doc[k] : [doc[k]];
    items.forEach((it, i) => check(s, it).forEach((e) => errs.push(k + '[' + i + '] ' + e)));
  }
  return errs;
}

let failed = 0;
let n = 0;
const dir = path.join(root, 'examples');
for (const f of fs.readdirSync(dir).filter((x) => x.endsWith('.json')).sort()) {
  const prefix = f.replace(/\.json$/, '').split('.')[0];
  const doc = JSON.parse(fs.readFileSync(path.join(dir, f), 'utf8'));
  let errs;
  if (prefix === 'board-full') errs = checkBoardFull(doc);
  else errs = check(SPECIAL[prefix] || prefix, doc);
  if (prefix === 'changes-response') doc.items.forEach((it, i) => check('change-item', it).forEach((e) => errs.push('items[' + i + '] ' + e)));
  if (prefix === 'problem' && doc.code !== f.split('.')[1]) errs.push('code != nome do arquivo');
  n++;
  if (errs.length) { failed++; console.error('FAIL', f, '\n  ' + errs.join('\n  ')); } else console.log('ok  ', f);
}
console.log((n - failed) + '/' + n + ' exemplos válidos');
process.exit(failed ? 1 : 0);
