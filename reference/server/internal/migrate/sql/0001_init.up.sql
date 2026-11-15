-- akanban reference server: esquema inicial (multi-tenant; tenant_id em toda tabela).
CREATE TABLE clients (
    client_id    text PRIMARY KEY,
    secret_hash  text NOT NULL,
    tenant_id    text NOT NULL,
    scopes       text[] NOT NULL,
    principal_id text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE client_grants (
    client_id text NOT NULL REFERENCES clients(client_id) ON DELETE CASCADE,
    tenant_id text NOT NULL,
    board_id  text
);
CREATE UNIQUE INDEX client_grants_uq ON client_grants (client_id, COALESCE(board_id, ''));

CREATE TABLE workspace_access (
    client_id    text NOT NULL REFERENCES clients(client_id) ON DELETE CASCADE,
    tenant_id    text NOT NULL,
    workspace_id text NOT NULL,
    PRIMARY KEY (client_id, workspace_id)
);

CREATE TABLE workspace_seq (
    tenant_id    text NOT NULL,
    workspace_id text NOT NULL,
    last         bigint NOT NULL DEFAULT 0,
    purged_upto  bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (tenant_id, workspace_id)
);

CREATE TABLE principals (
    tenant_id     text NOT NULL,
    workspace_id  text NOT NULL,
    id            text COLLATE "C" NOT NULL,
    kind          text NOT NULL,
    display_name  text NOT NULL,
    external_refs jsonb NOT NULL DEFAULT '[]',
    PRIMARY KEY (tenant_id, workspace_id, id)
);

CREATE TABLE resources (
    tenant_id    text NOT NULL,
    id           text COLLATE "C" NOT NULL,
    kind         text NOT NULL,
    workspace_id text NOT NULL,
    board_id     text,
    parent_id    text,
    column_id    text,
    scope        text NOT NULL DEFAULT '',
    rank         text COLLATE "C" NOT NULL DEFAULT '',
    ck           text COLLATE "C" NOT NULL,
    version      integer NOT NULL,
    seq          bigint NOT NULL,
    origin       text,
    created_by   text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL,
    updated_at   timestamptz NOT NULL,
    deleted_at   timestamptz,
    data         jsonb NOT NULL DEFAULT '{}',
    PRIMARY KEY (tenant_id, id)
);
CREATE INDEX resources_feed    ON resources (tenant_id, workspace_id, seq);
CREATE INDEX resources_board   ON resources (tenant_id, kind, board_id, ck, id);
CREATE INDEX resources_parent  ON resources (tenant_id, kind, parent_id, ck, id);
CREATE INDEX resources_scope   ON resources (tenant_id, kind, scope, rank, id);
CREATE INDEX resources_deleted ON resources (deleted_at) WHERE deleted_at IS NOT NULL;
CREATE UNIQUE INDEX resources_name_uq ON resources (tenant_id, board_id, kind, lower(data->>'name'))
    WHERE kind IN ('column', 'label', 'custom_field') AND deleted_at IS NULL;
CREATE UNIQUE INDEX resources_dep_uq ON resources (tenant_id, parent_id, (data->>'depends_on_card_id'))
    WHERE kind = 'dependency' AND deleted_at IS NULL;

CREATE TABLE ext_refs (
    tenant_id    text NOT NULL,
    workspace_id text NOT NULL,
    kind         text NOT NULL,
    system       text NOT NULL,
    ref_id       text NOT NULL,
    resource_id  text NOT NULL,
    PRIMARY KEY (tenant_id, workspace_id, kind, system, ref_id)
);
CREATE INDEX ext_refs_res ON ext_refs (tenant_id, resource_id);

CREATE TABLE idempotency (
    tenant_id   text NOT NULL,
    client_id   text NOT NULL,
    method      text NOT NULL,
    path        text NOT NULL,
    key         text NOT NULL,
    fingerprint text NOT NULL,
    state       text NOT NULL,
    status      integer,
    headers     jsonb,
    body        bytea,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, client_id, method, path, key)
);

CREATE TABLE webhook_subscriptions (
    tenant_id          text NOT NULL,
    id                 text COLLATE "C" NOT NULL,
    client_id          text NOT NULL,
    url                text NOT NULL,
    event_types        text[] NOT NULL,
    board_ids          text[] NOT NULL DEFAULT '{}',
    secret_current     bytea NOT NULL,
    secret_previous    bytea,
    previous_until     timestamptz,
    state              text NOT NULL,
    version            integer NOT NULL DEFAULT 1,
    failures           integer NOT NULL DEFAULT 0,
    extensions         jsonb NOT NULL DEFAULT '{}',
    created_at         timestamptz NOT NULL,
    updated_at         timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE INDEX webhook_subs_client ON webhook_subscriptions (tenant_id, client_id, created_at, id);

CREATE TABLE deliveries (
    tenant_id       text NOT NULL,
    id              text COLLATE "C" NOT NULL,
    subscription_id text NOT NULL,
    event_id        text NOT NULL,
    event_type      text NOT NULL,
    board_id        text,
    payload         bytea NOT NULL,
    state           text NOT NULL,
    attempt         integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz,
    last_status     integer,
    last_error      text,
    delivered_at    timestamptz,
    created_at      timestamptz NOT NULL,
    ck              text COLLATE "C" NOT NULL,
    PRIMARY KEY (tenant_id, id)
);
CREATE INDEX deliveries_due ON deliveries (next_attempt_at) WHERE state IN ('pending', 'retrying');
CREATE INDEX deliveries_sub ON deliveries (tenant_id, subscription_id, ck DESC, id);
