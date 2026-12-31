package identity

import _ "embed"

//go:embed project-archive.sql
var projectArchiveSchema string

const archiveTables = "portal_project_archives,portal_workspace_archives"
const archiveCalls = "public.portal_archive_project(text,text,text,uuid,boolean),public.portal_project_close_reason(text),public.portal_archive_workspace(text,text,uuid,text,timestamptz)"
const cleanupOperator = "public.portal_cleanup_operator(text,text,uuid)"

func archiveMigration() string { return projectArchiveSchema + workspaceArchiveSchema }
