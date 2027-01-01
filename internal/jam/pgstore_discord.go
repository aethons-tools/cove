package jam

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// migrationDrops reads, before a migration runs, what it is about to drop,
// by the migration's version.
var migrationDrops = map[int]func(ctx context.Context, tx pgx.Tx) ([]dropNote, error){
	57: discordDrops,
}

// discordDrops is what migration 0057 drops of what an older Jam stored for
// Discord: discord connections and the accounts on them (removed, kept as
// tombstones so past messages keep their authors' names), members' delivery
// addresses, channel bindings, each project's chat service and its roster
// humans' delivery addresses (the architecture book's upgrading page,
// "Upgrading past Discord").
func discordDrops(ctx context.Context, tx pgx.Tx) ([]dropNote, error) {
	var out []dropNote
	read := func(msg, query string, keys ...string) error {
		rows, err := tx.Query(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			vals := make([]any, len(keys))
			ptrs := make([]any, len(keys))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				return err
			}
			args := make([]any, 0, 2*len(keys))
			for i, k := range keys {
				args = append(args, k, vals[i])
			}
			out = append(out, dropNote{msg, args})
		}
		return rows.Err()
	}
	for _, q := range []struct {
		msg, query string
		keys       []string
	}{
		{"pgstore: removed a discord connection and its accounts",
			`SELECT c.id, c.name, c.status, (SELECT count(*) FROM accounts a WHERE a.connection_id = c.id AND a.status <> 'removed') AS n
			 FROM connections c WHERE c.kind = 'discord'
			 AND (c.status <> 'removed' OR EXISTS (SELECT 1 FROM accounts a WHERE a.connection_id = c.id AND a.status <> 'removed')) ORDER BY c.id`,
			[]string{"connection", "name", "status", "accounts"}},
		{"pgstore: dropped a member's delivery addresses",
			`SELECT project_id, user_id, jsonb_array_length(delivery) FROM memberships
			 WHERE jsonb_typeof(delivery) = 'array' AND jsonb_array_length(delivery) > 0 ORDER BY project_id, user_id`,
			[]string{"project", "user", "addresses"}},
		{"pgstore: dropped a channel's bindings",
			`SELECT c.id, c.kind, c.key, count(*) FROM channels c JOIN channel_bindings b ON b.channel_id = c.id
			 GROUP BY c.id, c.kind, c.key ORDER BY c.id`,
			[]string{"channel", "kind", "key", "bindings"}},
		{"pgstore: dropped a project's chat service",
			`SELECT id, doc->>'name', doc->>'chat_service' FROM projects WHERE doc ? 'chat_service' ORDER BY id`,
			[]string{"project", "name", "chat_service"}},
		{"pgstore: dropped a roster human's delivery addresses",
			`SELECT p.id, h->>'name' FROM projects p, jsonb_array_elements(p.doc #> '{roster,humans}') AS t(h)
			 WHERE jsonb_typeof(p.doc #> '{roster,humans}') = 'array' AND h ? 'delivery' ORDER BY p.id`,
			[]string{"project", "human"}},
	} {
		if err := read(q.msg, q.query, q.keys...); err != nil {
			return nil, err
		}
	}
	return out, nil
}
