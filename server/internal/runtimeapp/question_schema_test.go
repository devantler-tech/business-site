package runtimeapp

import "testing"

func TestMigrationQuestionSchemaAndRole(t *testing.T) {
	verifyWorkSchema(t, "portal_question_drafts", "public.portal_pending_question(text)",
		"public.portal_release_work_checked(text,bigint,text,bigint,text,text,text,bigint,boolean)")
}
