//go:build integration

package jam

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
	"github.com/aethons-tools/cove/internal/kittree"
)

// TruncateAllForTest clears every control-plane table and resets the in-memory
// cache, so an integration test can start each case from an empty store while
// reusing the connection pool. Test-only: compiled only under the integration
// build tag.
func (s *PostgresStore) TruncateAllForTest(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `TRUNCATE book_page_old_paths, book_page_aliases, book_tree_requests, book_tree_page_revisions, book_tree_files, book_tree_pages, book_tree_books, book_request_files, book_requests, book_revisions, book_files, books, book_sets, unit_outbox, unit_aliases, unit_state, unit_events, units, adapter_cursors, channel_reads, channel_members, channel_bindings, channels, actors, roles, kits, instance_setup, instances, destinations, model_specs, assistant_specs, projects, standing_sessions, share_grants, push_subscriptions, app_tokens, session_colors, plugin_revs, kept_session_records, ended_sessions, rail_orders, user_prefs, app_scopes, managers, legacy_human_aliases, memberships, accounts, connections, user_oidc, user_logins, users, participants, config_marks, kit_trees, kit_blobs, kit_drafts`); err != nil {
		return err
	}
	// short_id_seq also numbers the intercom's kinds: clear only this store's.
	if _, err := s.pool.Exec(ctx, `DELETE FROM short_id_seq WHERE kind IN ('chn', 'ses', 'acc', 'apt')`); err != nil {
		return err
	}
	// The Jam context lives in jam_settings, which is not truncated (it also
	// holds migration markers); clear only the config rows.
	if _, err := s.pool.Exec(ctx, `DELETE FROM jam_settings WHERE key IN ('context', 'config_source', 'operator_notes')`); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.roles = map[ident.ID]map[string]Role{}
	s.actors = map[string]Actor{}
	s.dests = map[string]Destination{}
	s.specs = map[string]ModelSpec{}
	s.aspecs = map[string]AssistantSpec{}
	s.kits = map[string]Kit{}
	s.kitTrees = map[string]kittree.Tree{}
	s.kitBlobs = map[string][]byte{}
	s.kitDrafts = map[string]KitDraft{}
	s.instances = map[string]Instance{}
	s.projects = map[string]Project{}
	s.removedProjects = map[ident.ID]Project{}
	s.users = map[ident.ID]User{}
	s.connections = map[ident.ID]Connection{}
	s.accounts = map[ident.ID]Account{}
	s.members = map[ident.ID]map[ident.ID]Membership{}
	s.aliases = map[string]map[string]ident.ID{}
	s.standing = map[standingKey]standingEntry{}
	s.grants = map[string]map[ident.ID]ShareGrant{}
	s.pushSubs = map[string]PushSubscription{}
	s.appTokens = map[ident.ID]AppToken{}
	s.appTokenByHash = map[string]ident.ID{}
	s.sessionColors = map[string]string{}
	s.pluginRevs = map[string]PluginRev{}
	s.ended = map[string]Instance{}
	s.railOrders = map[ident.ID]map[RailSection][]string{}
	s.userPrefs = map[ident.ID]map[string]json.RawMessage{}
	s.appScopes = map[ident.ID]appScope{}
	s.managers = map[string]ManagerRecord{}
	s.setup = map[string]map[string]SetupSnapshot{}
	s.records = map[string]SessionRecord{}
	s.channels = map[ident.ID]Channel{}
	s.chanMembers = map[ident.ID][]ChannelMember{}
	s.reads = map[ident.ID]map[ident.ID]int64{}
	s.marks = map[ConfigKey]ConfigMark{}
	s.jamContext = sessionctx.Layer{}
	s.configSource = nil
	s.jamNotes = ""
	return nil
}

// MigrateUpToForTest applies the migrations up to version v to the database
// at dsn: a database as an older Jam left it.
func MigrateUpToForTest(ctx context.Context, dsn string, v int) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	return (&PostgresStore{memState: newMemState(), pool: pool, log: slog.New(slog.NewTextHandler(discard{}, nil))}).migrateUpTo(ctx, v)
}
