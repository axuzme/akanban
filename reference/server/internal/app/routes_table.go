package app

// buildRoutes declara TODAS as operações do contrato (62 operações do openapi.yaml). O teste de matriz
// de acesso deriva o inventário do openapi e exige correspondência 1:1 com esta tabela.
func (s *Server) buildRoutes() []*route {
	var r []*route
	a := func(m, p string, h handler, o ...opt) { s.add(&r, m, p, h, o...) }
	B := "/akanban/v1"
	a("GET", "/healthz", s.hHealth, pubNoRL())
	a("GET", "/readyz", s.hReady, pubNoRL())
	a("GET", "/.well-known/akanban", s.hDiscovery, pub())
	a("POST", "/oauth/token", s.hToken, pub(), formBody())

	a("GET", B+"/workspaces", s.hListWorkspaces, lst("include_deleted", "external_ref"))
	a("POST", B+"/workspaces", s.hCreateWorkspace, cw("workspaces_write", idm()))
	a("GET", B+"/workspaces/{wid}", s.hGet("workspace"))
	a("GET", B+"/workspaces/{wid}/boards", s.hListBoards, lst("include_deleted", "external_ref", "archived", "updated_since"))
	a("POST", B+"/workspaces/{wid}/boards", s.hCreate(createSpec{kind: "board", parentKind: "workspace", loc: "boards", schema: schBoard, build: buildBoard}), cw("write", idm()))
	a("GET", B+"/boards/{id}", s.hGet("board"))
	a("PATCH", B+"/boards/{id}", s.hPatch(patchSpec{kind: "board", schema: schBoard}), cw("write", wr()))
	a("DELETE", B+"/boards/{id}", s.hDelete("board", delBoard), cw("write", wr()))

	a("GET", B+"/boards/{id}/columns", s.listChildren("board", "column", "board", "rank", false), cw("columns", lst("include_deleted", "external_ref", "updated_since")))
	a("POST", B+"/boards/{id}/columns", s.colMutGuard(true, false, s.hCreate(createSpec{kind: "column", parentKind: "board", loc: "columns", schema: schColumn, build: buildColumn})), cw("columns_mutable", idm()))
	a("GET", B+"/columns/{id}", s.hGet("column"), capab("columns"))
	a("PATCH", B+"/columns/{id}", s.colMutGuard(false, false, s.hPatch(patchSpec{kind: "column", schema: schColumn})), cw("columns_mutable", wr()))
	a("DELETE", B+"/columns/{id}", s.colMutGuard(false, true, s.hDelete("column", delColumn)), cw("columns_mutable", wr()))
	a("POST", B+"/columns/{id}/move", s.colMutGuard(false, false, s.hMoveColumn), cw("columns_mutable", idm()))

	a("GET", B+"/boards/{id}/cards", s.hListCards, lst("include_deleted", "external_ref", "column_id", "assignee", "label_id", "parent_card_id", "updated_since", "q"))
	a("POST", B+"/boards/{id}/cards", s.hCreate(createSpec{kind: "card", parentKind: "board", loc: "cards", schema: schCard, build: buildCard}), cw("write", idm()))
	a("GET", B+"/cards/{id}", s.hGet("card"))
	a("PATCH", B+"/cards/{id}", s.hPatch(patchSpec{kind: "card", schema: schCard, prep: prepCard}), cw("write", wr()))
	a("DELETE", B+"/cards/{id}", s.hDelete("card", delCard), cw("write", wr()))
	a("POST", B+"/cards/{id}/move", s.hMoveCard, cw("write", idm()))

	a("GET", B+"/cards/{id}/checklists", s.listChildren("card", "checklist", "parent", "rank", false), cw("checklists", lst("include_deleted", "external_ref")))
	a("POST", B+"/cards/{id}/checklists", s.hCreate(createSpec{kind: "checklist", parentKind: "card", loc: "checklists", schema: schChecklist, build: buildChecklist}), cw("checklists", idm()))
	a("PATCH", B+"/checklists/{id}", s.hPatch(patchSpec{kind: "checklist", schema: schChecklist}), cw("checklists", wr()))
	a("DELETE", B+"/checklists/{id}", s.hDelete("checklist", delChecklist), cw("checklists", wr()))
	a("GET", B+"/checklists/{id}/items", s.listChildren("checklist", "checklist_item", "parent", "rank", false), cw("checklists", lst("include_deleted", "external_ref")))
	a("POST", B+"/checklists/{id}/items", s.hCreate(createSpec{kind: "checklist_item", parentKind: "checklist", loc: "items", schema: schItem, build: buildItem}), cw("checklists", idm()))
	a("PATCH", B+"/items/{id}", s.hPatch(patchSpec{kind: "checklist_item", schema: schItemPatch, prep: prepItem}), cw("checklists", wr()))
	a("DELETE", B+"/items/{id}", s.hDelete("checklist_item", delSimple), cw("checklists", wr()))
	a("POST", B+"/items/{id}/move", s.hMoveItem, cw("checklists", idm()))

	a("GET", B+"/boards/{id}/labels", s.listChildren("board", "label", "board", "created", false), cw("labels", lst("include_deleted", "external_ref", "updated_since")))
	a("POST", B+"/boards/{id}/labels", s.hCreate(createSpec{kind: "label", parentKind: "board", loc: "labels", schema: schLabel, build: buildLabel}), cw("labels", idm()))
	a("PATCH", B+"/labels/{id}", s.hPatch(patchSpec{kind: "label", schema: schLabel}), cw("labels", wr()))
	a("DELETE", B+"/labels/{id}", s.hDelete("label", delLabel), cw("labels", wr()))

	a("GET", B+"/boards/{id}/custom-fields", s.listChildren("board", "custom_field", "board", "rank", false), cw("custom_fields", lst("include_deleted", "external_ref")))
	a("POST", B+"/boards/{id}/custom-fields", s.hCreate(createSpec{kind: "custom_field", parentKind: "board", loc: "custom-fields", schema: schCF, build: buildCF}), cw("custom_fields", idm()))
	a("PATCH", B+"/custom-fields/{id}", s.hPatch(patchSpec{kind: "custom_field", schema: schCF, prep: prepCF}), cw("custom_fields", wr()))
	a("DELETE", B+"/custom-fields/{id}", s.hDelete("custom_field", delCF), cw("custom_fields", wr()))

	a("GET", B+"/cards/{id}/comments", s.listChildren("card", "comment", "parent", "created", false), cw("comments", lst("include_deleted", "external_ref")))
	a("POST", B+"/cards/{id}/comments", s.hCreate(createSpec{kind: "comment", parentKind: "card", loc: "comments", schema: schComment, build: buildComment}), cw("comments", idm()))
	a("PATCH", B+"/comments/{id}", s.hPatch(patchSpec{kind: "comment", schema: schComment, prep: prepComment}), cw("comments", wr()))
	a("DELETE", B+"/comments/{id}", s.hDelete("comment", delSimple), cw("comments", wr()))

	a("GET", B+"/cards/{id}/attachments", s.listChildren("card", "attachment", "parent", "created", false), cw("attachments", lst("include_deleted", "external_ref")))
	a("POST", B+"/cards/{id}/attachments", s.hCreate(createSpec{kind: "attachment", parentKind: "card", loc: "attachments", schema: schAttach, build: buildAttachment}), cw("attachments", idm()))
	a("DELETE", B+"/attachments/{id}", s.hDelete("attachment", delSimple), cw("attachments", wr()))

	a("GET", B+"/cards/{id}/dependencies", s.listChildren("card", "dependency", "parent", "created", false), cw("dependencies", lst("include_deleted", "external_ref")))
	a("POST", B+"/cards/{id}/dependencies", s.hCreate(createSpec{kind: "dependency", parentKind: "card", loc: "dependencies", schema: schDep, build: buildDependency}), cw("dependencies", idm()))
	a("DELETE", B+"/dependencies/{id}", s.hDelete("dependency", delSimple), cw("dependencies", wr()))

	a("GET", B+"/workspaces/{wid}/principals", s.hPrincipals, cw("principals", lst()))
	a("GET", B+"/workspaces/{wid}/changes", s.hChanges, cw("sync", lst()))

	a("GET", B+"/webhook-subscriptions", s.hListSubs, cw("webhooks", lst()))
	a("POST", B+"/webhook-subscriptions", s.hCreateSub, cw("webhooks", idm()))
	a("GET", B+"/webhook-subscriptions/{id}", s.hGetSub, capab("webhooks"))
	a("PATCH", B+"/webhook-subscriptions/{id}", s.hPatchSub, cw("webhooks", wr()))
	a("DELETE", B+"/webhook-subscriptions/{id}", s.hDeleteSub, cw("webhooks", wr()))
	a("POST", B+"/webhook-subscriptions/{id}/rotate-secret", s.hRotate, cw("webhooks", idm()))
	a("POST", B+"/webhook-subscriptions/{id}/ping", s.hPing, cw("webhooks", idm()))
	a("GET", B+"/webhook-subscriptions/{id}/deliveries", s.hDeliveries, cw("webhooks", lst("state")))
	a("POST", B+"/webhook-subscriptions/{id}/deliveries/{delivery_id}/redeliver", s.hRedeliver, cw("webhooks", idm()))
	return r
}
