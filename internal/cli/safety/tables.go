package safety

import "strings"

// wordSet is the set of the white-space separated words of s.
func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// phraseSet is wordSet with each '_' in a word read as a space: the set of
// the phrases "MATERIALIZED VIEW", "OWNED BY".
func phraseSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[strings.ReplaceAll(w, "_", " ")] = true
	}
	return m
}

// adminObjects make CREATE/ALTER/DROP of them admin: the cluster and its
// databases, roles, tablespaces, replication, foreign servers, extensions
// (whose scripts run as their installer), event triggers, languages,
// access methods, default privileges, and DROP OWNED.
var adminObjects = phraseSet(`DATABASE ROLE USER GROUP TABLESPACE SYSTEM SUBSCRIPTION PUBLICATION
SERVER FOREIGN_DATA_WRAPPER USER_MAPPING EXTENSION EVENT_TRIGGER LANGUAGE ACCESS_METHOD DEFAULT_PRIVILEGES
OWNED OWNED_BY`)

// unnamedObjects take no name after the type: ALTER SYSTEM SET …, ALTER
// DEFAULT PRIVILEGES …, DROP OWNED BY ….
var unnamedObjects = phraseSet(`SYSTEM DEFAULT_PRIVILEGES OWNED OWNED_BY`)

// The volatile built-ins (scripts/gen-safety-funcs.sh lists the rest, which
// cannot write), by what a call does. A volatile built-in on none of these
// lists is write: fail closed.
var (
	// readVolatile only read, though volatile: clocks, randomness, sizes,
	// session-level locks and settings (setConfig reads which), the server's state and files.
	readVolatile = wordSet(`clock_timestamp current_query currval lastval gen_random_uuid uuidv4 uuidv7
random random_normal array_sample array_shuffle setseed set_config timeofday pg_sleep pg_sleep_for
pg_sleep_until txid_status pg_xact_status pg_xact_commit_timestamp pg_xact_commit_timestamp_origin
pg_last_committed_xact pg_advisory_lock pg_advisory_lock_shared pg_advisory_unlock pg_advisory_unlock_all
pg_advisory_unlock_shared pg_advisory_xact_lock pg_advisory_xact_lock_shared pg_try_advisory_lock
pg_try_advisory_lock_shared pg_try_advisory_xact_lock pg_try_advisory_xact_lock_shared pg_blocking_pids
pg_safe_snapshot_blocking_pids pg_isolation_test_session_is_blocked pg_control_checkpoint pg_control_init
pg_control_recovery pg_control_system pg_current_logfile pg_current_wal_flush_lsn pg_current_wal_insert_lsn
pg_current_wal_lsn pg_last_wal_receive_lsn pg_last_wal_replay_lsn pg_last_xact_replay_timestamp
pg_is_in_recovery pg_is_wal_replay_paused pg_get_wal_replay_pause_state pg_jit_available pg_database_size
pg_relation_size pg_table_size pg_indexes_size pg_total_relation_size pg_tablespace_size
pg_collation_actual_version pg_database_collation_actual_version pg_export_snapshot pg_get_aios
pg_get_backend_memory_contexts pg_get_dsm_registry_allocations pg_get_loaded_modules
pg_get_multixact_members pg_get_multixact_stats pg_get_sequence_data
pg_get_shmem_allocations pg_get_shmem_allocations_numa pg_get_wait_events pg_get_wal_resource_managers
pg_get_wal_summarizer_state pg_available_wal_summaries pg_wal_summary_contents pg_hba_file_rules
pg_ident_file_mappings pg_show_all_file_settings pg_lock_status pg_notification_queue_usage
pg_partition_ancestors pg_partition_tree pg_prepared_xact pg_sequence_last_value
pg_show_replication_origin_status pg_replication_origin_progress pg_replication_origin_session_is_setup
pg_replication_origin_session_progress pg_logical_slot_peek_changes pg_logical_slot_peek_binary_changes
pg_read_file pg_read_file_old pg_read_binary_file pg_stat_file pg_stat_clear_snapshot
pg_stat_force_next_flush pg_stat_have_stats lo_open lo_close lo_lseek lo_lseek64 lo_tell lo_tell64 loread
lo_get cursor_to_xml cursor_to_xmlschema`)

	// readVolatilePrefixes are families of read-only volatile built-ins.
	readVolatilePrefixes = []string{"pg_ls_", "pg_stat_get_"}

	// sequenceFuncs advance a sequence, which no rollback undoes.
	sequenceFuncs = wordSet(`nextval setval`)

	// writeFuncs change data: large objects, notifications, logical
	// decoding messages, BRIN summaries, GIN pending lists.
	writeFuncs = wordSet(`lo_creat lo_create lo_from_bytea lo_put lowrite lo_truncate lo_truncate64 lo_unlink
pg_notify pg_logical_emit_message brin_desummarize_range brin_summarize_new_values brin_summarize_range
gin_clean_pending_list`)

	// adminFuncs act on the server: other sessions, configuration, WAL,
	// replication, statistics, the server's file system.
	adminFuncs = wordSet(`lo_import lo_export pg_cancel_backend pg_terminate_backend pg_reload_conf
pg_rotate_logfile pg_rotate_logfile_old pg_switch_wal pg_create_restore_point pg_promote pg_wal_replay_pause
pg_wal_replay_resume pg_backup_start pg_backup_stop pg_create_logical_replication_slot
pg_create_physical_replication_slot pg_copy_logical_replication_slot pg_copy_physical_replication_slot
pg_drop_replication_slot pg_replication_slot_advance pg_sync_replication_slots pg_logical_slot_get_changes
pg_logical_slot_get_binary_changes pg_replication_origin_advance pg_replication_origin_create
pg_replication_origin_drop pg_replication_origin_session_reset pg_replication_origin_session_setup
pg_replication_origin_xact_reset pg_replication_origin_xact_setup pg_log_backend_memory_contexts
pg_log_standby_snapshot pg_import_system_collations pg_extension_config_dump pg_nextoid
pg_stop_making_pinned_objects pg_clear_attribute_stats pg_clear_extended_stats pg_clear_relation_stats
pg_restore_attribute_stats pg_restore_extended_stats pg_restore_relation_stats pg_stat_statements_reset`)

	// adminPrefixes are families of admin built-ins.
	adminPrefixes = []string{"pg_stat_reset", "binary_upgrade_"}

	// dynamicFuncs run SQL text the classifier cannot see: as a query
	// (query_to_xml('…'), ts_stat('…')) or on another server (dblink).
	dynamicFuncs = wordSet(`query_to_xml query_to_xml_and_xmlschema query_to_xmlschema ts_stat ts_rewrite
plpgsql_inline_handler plpgsql_call_handler dblink dblink_exec dblink_open dblink_fetch dblink_send_query
dblink_get_result dblink_connect dblink_connect_u`)
)
