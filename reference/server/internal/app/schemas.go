package app

// with une schemas (extra sobrescreve base) e acrescenta external_refs/extensions.
func with(parts ...schemaT) schemaT {
	out := schemaT{"external_refs": {k: fRefs}, "extensions": {k: fExt}}
	for _, p := range parts {
		for k, v := range p {
			out[k] = v
		}
	}
	return out
}

// without devolve cópia do schema sem as chaves dadas.
func without(s schemaT, keys ...string) schemaT {
	out := schemaT{}
	for k, v := range s {
		out[k] = v
	}
	for _, k := range keys {
		delete(out, k)
	}
	return out
}

var prios = []string{"none", "low", "normal", "high", "urgent"}
var cats = []string{"todo", "doing", "done", "cancelled"}
var roles = []string{"backlog", "in_progress", "review", "done"}
var fmts = []string{"plain", "markdown"}
var depTypes = []string{"finish_to_start", "start_to_start", "finish_to_finish", "start_to_finish"}
var cfTypes = []string{"text", "number", "date", "checkbox", "url", "select", "multiselect", "user"}

var (
	schWorkspace = with(schemaT{"name": {k: fString, req: true, min: 1, max: 200}, "description": {k: fString, null: true, max: 5000}})
	schBoard     = with(schemaT{"name": {k: fString, req: true, min: 1, max: 200}, "description": {k: fString, null: true, max: 5000},
		"archived": {k: fBool}})
	schColumn = with(schemaT{"name": {k: fString, req: true, min: 1, max: 200}, "category": {k: fEnum, req: true, enum: cats},
		"color": {k: fColor, null: true}, "wip_limit": {k: fInt, null: true, min: 1},
		"is_terminal": {k: fBool, reset: false}, "role": {k: fEnum, null: true, enum: roles}})
	schCard = with(schemaT{"column_id": {k: fID}, "parent_card_id": {k: fID, null: true},
		"title": {k: fString, req: true, min: 1, max: 500}, "description": {k: fString, null: true},
		"description_format": {k: fEnum, enum: fmts}, "priority": {k: fEnum, enum: prios, reset: "normal"},
		"start_at": {k: fDate, null: true}, "due_at": {k: fDate, null: true}, "all_day": {k: fBool},
		"assignees": {k: fAssignees}, "label_ids": {k: fIDList, max: 100}, "custom_fields": {k: fObject}})
	schChecklist = with(schemaT{"title": {k: fString, max: 200}})
	schItem      = with(schemaT{"checklist_id": {k: fID}, "text": {k: fString, req: true, min: 1, max: 1000},
		"done": {k: fBool}, "assignee": {k: fID, null: true}, "due_at": {k: fDate, null: true}})
	schItemPatch = without(schItem, "checklist_id")
	schLabel     = with(schemaT{"name": {k: fString, req: true, min: 1, max: 60}, "color": {k: fColor, req: true}})
	schCF        = with(schemaT{"name": {k: fString, req: true, min: 1, max: 100}, "type": {k: fEnum, req: true, enum: cfTypes},
		"options": {k: fOptions}})
	schComment = with(schemaT{"body": {k: fString, req: true, min: 1, max: 20000}, "body_format": {k: fEnum, enum: fmts}})
	schAttach  = with(schemaT{"name": {k: fString, req: true, min: 1, max: 255}, "media_type": {k: fMedia, req: true},
		"size_bytes": {k: fInt, null: true}, "url": {k: fURL, req: true}, "sha256": {k: fHex64, null: true}})
	schDep  = with(schemaT{"depends_on_card_id": {k: fID, req: true}, "type": {k: fEnum, enum: depTypes}})
	schMove = schemaT{"before_id": {k: fID}, "after_id": {k: fID}, "column_id": {k: fID}, "checklist_id": {k: fID},
		"position": {k: fInt}}
	schSub = schemaT{"url": {k: fString, req: true, min: 1, max: 2048}, "event_types": {k: fStrList, req: true, max: 64},
		"board_ids": {k: fIDList, null: true, max: 100}, "extensions": {k: fExt}}
	schSubPatch = without(with(schSub, schemaT{"state": {k: fEnum, enum: []string{"active", "paused", "disabled"}}}), "external_refs")
)
