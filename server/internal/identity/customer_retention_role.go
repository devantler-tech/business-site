package identity

import "context"

// Check the actual login in the snapshot used for the count, even for an
// empty directory. Read-only transactions alone do not restrict a writer's
// grants. Refuse filtered relations and missing reads before contacting the
// directory. Require column grants on the six inputs. Only the extension's
// two original public statistics views are exempt from the extra read check.
func retentionReaderAllowed(ctx context.Context, db queryRower, login string) bool {
	var allowed bool
	err := db.QueryRow(ctx, `WITH required(relation,fields) AS (VALUES
 ('portal_schema_version',ARRAY['version','checksum']),
 ('portal_customer_deletions',ARRAY['issuer','subject','confirmed_at']),
 ('portal_memberships',ARRAY['issuer','subject']),
 ('portal_invitations',ARRAY['issuer','subject','role','client_id','expires_at','revoked']),
 ('portal_membership_transitions',ARRAY['issuer','subject','role','client_id','kind','incarnation','recorded_at']),
 ('portal_customer_account_closures',ARRAY['membership_event','remove_by'])
), objects AS (
 SELECT c.oid,c.relowner,c.relname,c.relkind,c.relrowsecurity,c.relacl,c.relnamespace,n.nspname
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname<>'information_schema' AND n.nspname !~ '^pg_'
), statistics_views AS (
 SELECT c.oid FROM objects c
 JOIN pg_depend d ON d.classid='pg_class'::regclass AND d.objid=c.oid AND d.objsubid=0
 JOIN pg_extension e ON d.refclassid='pg_extension'::regclass AND d.refobjid=e.oid AND d.refobjsubid=0
 JOIN pg_init_privs i ON i.classoid=d.classid AND i.objoid=c.oid AND i.objsubid=0
 WHERE c.relkind='v' AND c.relname IN ('pg_stat_statements','pg_stat_statements_info')
  AND d.deptype='e' AND e.extname='pg_stat_statements'
  AND c.relowner=e.extowner AND c.relnamespace=e.extnamespace
  AND i.privtype='e' AND c.relacl=i.initprivs
  AND EXISTS (SELECT FROM aclexplode(i.initprivs) g
   WHERE g.grantee=0 AND g.privilege_type='SELECT' AND NOT g.is_grantable)
)
 SELECT current_user::text=$1 AND session_user::text=$1 AND r.rolcanlogin
 AND NOT (r.rolsuper OR r.rolbypassrls OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication)
 AND NOT EXISTS (SELECT FROM pg_roles p WHERE p.oid<>r.oid AND pg_has_role(r.oid,p.oid,'MEMBER'))
 AND NOT has_parameter_privilege(r.oid,'session_replication_role','SET')
 AND has_schema_privilege(r.oid,'public','USAGE')
 AND NOT has_database_privilege(r.oid,current_database(),'CREATE')
 AND NOT EXISTS (SELECT FROM pg_namespace n WHERE has_schema_privilege(r.oid,n.oid,'CREATE') OR n.nspowner=r.oid)
 AND NOT EXISTS (
  SELECT FROM required q CROSS JOIN LATERAL unnest(q.fields) f(field)
  LEFT JOIN objects c ON c.nspname='public' AND c.relname=q.relation
  WHERE c.oid IS NULL OR c.relkind<>'r' OR c.relrowsecurity
    OR has_column_privilege(r.oid,c.oid,f.field,'SELECT') IS NOT TRUE)
 AND NOT EXISTS (
  SELECT FROM objects c
  LEFT JOIN required q ON c.nspname='public' AND c.relname=q.relation
  LEFT JOIN statistics_views s ON s.oid=c.oid
  WHERE c.relowner=r.oid OR
   (c.relkind IN ('r','p','v','m','f') AND (
    has_any_column_privilege(r.oid,c.oid,'INSERT,UPDATE,REFERENCES,SELECT WITH GRANT OPTION')
    OR has_table_privilege(r.oid,c.oid,'DELETE,TRUNCATE,TRIGGER,MAINTAIN')
    OR (s.oid IS NULL AND has_any_column_privilege(r.oid,c.oid,'SELECT') AND
     (q.relation IS NULL OR has_table_privilege(r.oid,c.oid,'SELECT') OR EXISTS (
      SELECT FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
       AND a.attname<>ALL(q.fields) AND has_column_privilege(r.oid,c.oid,a.attnum,'SELECT'))))))
   OR (c.relkind='S' AND has_sequence_privilege(r.oid,c.oid,'USAGE,UPDATE')))
 AND NOT EXISTS (
  SELECT FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace
  WHERE p.proowner=r.oid OR (n.nspname !~ '^pg_' AND n.nspname<>'information_schema'
   AND p.prosecdef AND has_function_privilege(r.oid,p.oid,'EXECUTE')))
 FROM pg_roles r WHERE r.rolname=current_user`, login).Scan(&allowed)
	return err == nil && allowed
}
