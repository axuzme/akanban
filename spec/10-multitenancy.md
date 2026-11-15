# Capítulo 10 — Multi-tenancy

## §10.1 Definição

**Tenant** é a fronteira de isolamento de dados do host (uma empresa, conta ou organização). Todo workspace pertence a exatamente um tenant. Um cliente OAuth pertence a exatamente um tenant (ou é multi-tenant por token distinto por tenant).

## §10.2 Regras normativas

- §10.2.1 **Fonte do tenant**: somente a claim verificada do token (§9.3). O tenant NUNCA é parâmetro da API; não há `tenant` em paths nem corpos.
- §10.2.1a Na opção A do adapter do CRM de exemplo (§16.9), a tradução para o header de tenant do CRM é feita por componente confiável do CRM, nunca pela ferramenta parceira; ids de tenant (`tnt_…`) são opacos (§1.5).
- §10.2.2 **Escopo total**: toda consulta ao armazenamento MUST ser filtrada por tenant (e, para recursos de board, por grant). Uma consulta sem filtro de tenant é defeito de segurança.
- §10.2.3 Toda tabela de domínio MUST carregar `tenant_id` e todo índice de acesso MUST incluí-lo.
- §10.2.4 Recurso de outro tenant responde `404 not-found`, indistinguível de inexistente (§9.5.2). Isto vale também para: ids em corpos (`column_id`, `parent_card_id`, `depends_on_card_id`, `before_id`, `after_id`, `label_ids`, `assignees[].principal_id`), filtros, `external_ref` e cursores.
- §10.2.5 Relacionamentos cruzando tenants MUST ser recusados (`422` quando o id referenciado existe em outro tenant **e** o chamador não pode saber disso: então responder o mesmo `422`/`404` que para id inexistente).
- §10.2.6 Cursores, ETags, chaves de idempotência e subscriptions são escopados por tenant (e `client_id`); reutilização entre tenants MUST NOT funcionar (cursor de outro tenant → `400 invalid-cursor`).
- §10.2.7 Ids NÃO DEVEM ser sequenciais previsíveis que permitam enumeração (UUIDv7 é aceitável pois não é adivinhável em sua parte aleatória); mesmo assim a defesa é a autorização, não a obscuridade.
- §10.2.8 `external_refs` e unicidade são por workspace (logo, por tenant).

## §10.3 Isolamento de eventos e feed

- §10.3.1 Eventos e `/changes` só incluem recursos do tenant e dos boards com grant ao `client_id` da subscription/token.
- §10.3.2 O `source` do CloudEvent contém o `wid`, que não é segredo mas não pode ser usado como autorização.
- §10.3.3 Recursos compartilhados entre tenants (workspaces conectados) estão fora do escopo da v0.1.0.

## §10.4 Operação

- §10.4.1 Limites e rate limit são por `client_id` (e opcionalmente por tenant, §11).
- §10.4.2 Exclusão de tenant remove todos os seus dados, tombstones e outbox; backups seguem política de retenção do host (§12.6).
- §10.4.3 Logs MUST incluir `tenant` e `client_id` para auditoria, MUST NOT incluir corpos de recurso.
