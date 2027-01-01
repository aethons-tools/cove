package jam

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/jackc/pgx/v5"
)

// ---- registry mutators: Lock; prepare via memState; SQL (one tx); apply ----

func (s *PostgresStore) CreateUser(u User) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, err := s.prepareCreateUser(u)
	if err != nil {
		return User{}, err
	}
	if err := s.registryTx("CreateUser", func(ctx context.Context, tx pgx.Tx) error {
		return putUserTx(ctx, tx, u, nil)
	}); err != nil {
		return User{}, err
	}
	s.applyPutUser(u)
	return copyUser(u), nil
}

func (s *PostgresStore) RenameUser(id ident.ID, name string) error {
	return s.putUserWith("RenameUser", func() (User, error) { return s.prepareRenameUser(id, name) })
}

func (s *PostgresStore) SetUserLogins(id ident.ID, logins []string) error {
	return s.putUserWith("SetUserLogins", func() (User, error) { return s.prepareSetUserLogins(id, logins) })
}

func (s *PostgresStore) SetUserOIDC(id ident.ID, ids []OIDCIdentity) error {
	return s.putUserWith("SetUserOIDC", func() (User, error) { return s.prepareSetUserOIDC(id, ids) })
}

func (s *PostgresStore) RemoveUser(id ident.ID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, unlinked, err := s.prepareRemoveUser(id)
	if err != nil {
		return err
	}
	if err := s.registryTx("RemoveUser", func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM memberships WHERE user_id = $1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM push_subscriptions WHERE user_id = $1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM app_tokens WHERE user_id = $1`, id); err != nil {
			return err
		}
		return putUserTx(ctx, tx, u, unlinked)
	}); err != nil {
		return err
	}
	s.applyPutUser(u)
	for _, a := range unlinked {
		s.applyPutAccount(a)
	}
	s.applyDropMemberships(id)
	s.applyDropPushSubscriptions(id)
	s.applyDropAppTokens(id)
	return nil
}

func (s *PostgresStore) putUserWith(op string, prepare func() (User, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, err := prepare()
	if err != nil {
		return err
	}
	if err := s.registryTx(op, func(ctx context.Context, tx pgx.Tx) error {
		return putUserTx(ctx, tx, u, nil)
	}); err != nil {
		return err
	}
	s.applyPutUser(u)
	return nil
}

func (s *PostgresStore) CreateConnection(c Connection) (Connection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.prepareCreateConnection(c)
	if err != nil {
		return Connection{}, err
	}
	if err := s.registryTx("CreateConnection", func(ctx context.Context, tx pgx.Tx) error {
		return putConnectionTx(ctx, tx, c)
	}); err != nil {
		return Connection{}, err
	}
	s.applyPutConnection(c)
	return c, nil
}

func (s *PostgresStore) RenameConnection(id ident.ID, name string) error {
	return s.putConnectionWith("RenameConnection", func() (Connection, error) { return s.prepareRenameConnection(id, name) })
}

func (s *PostgresStore) SetConnectionCred(id ident.ID, cred string) error {
	return s.putConnectionWith("SetConnectionCred", func() (Connection, error) { return s.prepareSetConnectionCred(id, cred) })
}

func (s *PostgresStore) RemoveConnection(id ident.ID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.prepareRemoveConnection(id)
	if err != nil {
		return err
	}
	if err := s.registryTx("RemoveConnection", func(ctx context.Context, tx pgx.Tx) error {
		for _, a := range r.Accounts {
			if err := putAccountTx(ctx, tx, a); err != nil {
				return err
			}
		}
		for _, ch := range r.Channels {
			if err := putChannelTx(ctx, tx, ch); err != nil {
				return err
			}
		}
		return putConnectionTx(ctx, tx, r.Connection)
	}); err != nil {
		return err
	}
	s.applyRemoveConnection(r)
	return nil
}

func (s *PostgresStore) putConnectionWith(op string, prepare func() (Connection, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := prepare()
	if err != nil {
		return err
	}
	if err := s.registryTx(op, func(ctx context.Context, tx pgx.Tx) error {
		return putConnectionTx(ctx, tx, c)
	}); err != nil {
		return err
	}
	s.applyPutConnection(c)
	return nil
}

func (s *PostgresStore) UpsertAccount(a Account) (Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, displaced, err := s.prepareUpsertAccount(a)
	if err != nil {
		return Account{}, err
	}
	if err := s.registryTx("UpsertAccount", func(ctx context.Context, tx pgx.Tx) error {
		// The stale holder gives up the handle first: live handles are unique.
		for _, d := range displaced {
			if err := putAccountTx(ctx, tx, d); err != nil {
				return err
			}
		}
		return putAccountTx(ctx, tx, a)
	}); err != nil {
		return Account{}, err
	}
	for _, d := range displaced {
		s.applyPutAccount(d)
	}
	s.applyPutAccount(a)
	return a, nil
}

func (s *PostgresStore) LinkAccount(id, userID ident.ID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.prepareLinkAccount(id, userID)
	if err != nil {
		return err
	}
	if err := s.registryTx("LinkAccount", func(ctx context.Context, tx pgx.Tx) error {
		return putAccountTx(ctx, tx, a)
	}); err != nil {
		return err
	}
	s.applyPutAccount(a)
	return nil
}

// ---- SQL ----

func (s *PostgresStore) registryTx(op string, fn func(ctx context.Context, tx pgx.Tx) error) error {
	ctx := context.Background()
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(ctx, tx) }); err != nil {
		return fmt.Errorf("pgstore: %s: %w", op, err)
	}
	return nil
}

func insertParticipantTx(ctx context.Context, tx pgx.Tx, id ident.ID) error {
	return insertParticipantAsTx(ctx, tx, id, id.Kind())
}

// insertParticipantAsTx records id in participants as kind k. A new channel,
// session or account takes its kind's next short id (short_ids.go).
func insertParticipantAsTx(ctx context.Context, tx pgx.Tx, id ident.ID, k ident.Kind) error {
	if !storeShortKind(k) {
		_, err := tx.Exec(ctx, `INSERT INTO participants (id, kind) VALUES ($1,$2) ON CONFLICT (id) DO NOTHING`, id, string(k))
		return err
	}
	_, err := tx.Exec(ctx,
		`WITH new AS (SELECT 1 WHERE NOT EXISTS (SELECT 1 FROM participants WHERE id = $1)),
		 seq AS (`+nextShortSQL("$2", "new")+`)
		 INSERT INTO participants (id, kind, short_id) SELECT $1, $2, n FROM seq ON CONFLICT (id) DO NOTHING`,
		id, string(k))
	return err
}

// putUserTx upserts u, replaces its login and OIDC rows (a removed user has
// none), and writes the accounts the change unlinked.
func putUserTx(ctx context.Context, tx pgx.Tx, u User, unlinked []Account) error {
	if err := insertParticipantTx(ctx, tx, u.ID); err != nil {
		return err
	}
	doc, err := json.Marshal(u)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO users (id, name, status, doc) VALUES ($1,$2,$3,$4)
		 ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, status = EXCLUDED.status, doc = EXCLUDED.doc, updated_at = now()`,
		u.ID, u.Name, string(u.Status), doc); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM user_logins WHERE user_id = $1`, u.ID); err != nil {
		return err
	}
	for _, l := range u.Logins {
		if _, err := tx.Exec(ctx, `INSERT INTO user_logins (login, user_id) VALUES ($1,$2)`, l, u.ID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM user_oidc WHERE user_id = $1`, u.ID); err != nil {
		return err
	}
	for _, o := range u.OIDC {
		if _, err := tx.Exec(ctx, `INSERT INTO user_oidc (issuer, subject, user_id) VALUES ($1,$2,$3)`, o.Issuer, o.Subject, u.ID); err != nil {
			return err
		}
	}
	for _, a := range unlinked {
		if err := putAccountTx(ctx, tx, a); err != nil {
			return err
		}
	}
	return nil
}

func putConnectionTx(ctx context.Context, tx pgx.Tx, c Connection) error {
	if err := insertParticipantTx(ctx, tx, c.ID); err != nil {
		return err
	}
	doc, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO connections (id, kind, name, status, doc) VALUES ($1,$2,$3,$4,$5)
		 ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, status = EXCLUDED.status, doc = EXCLUDED.doc, updated_at = now()`,
		c.ID, c.Kind, c.Name, string(c.Status), doc)
	return err
}

func putAccountTx(ctx context.Context, tx pgx.Tx, a Account) error {
	if err := insertParticipantTx(ctx, tx, a.ID); err != nil {
		return err
	}
	doc, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO accounts (id, connection_id, service_uid, handle, user_id, status, doc)
		 VALUES ($1,$2,NULLIF($3,''),NULLIF($4,''),NULLIF($5,''),$6,$7)
		 ON CONFLICT (id) DO UPDATE SET service_uid = EXCLUDED.service_uid, handle = EXCLUDED.handle,
		   user_id = EXCLUDED.user_id, status = EXCLUDED.status, doc = EXCLUDED.doc, updated_at = now()`,
		a.ID, a.ConnectionID, a.ServiceUID, a.Handle, string(a.UserID), string(a.Status), doc)
	return err
}

// loadRegistry fills the registry maps from their docs (load's registry part).
func (s *PostgresStore) loadRegistry(ctx context.Context) error {
	if err := s.loadDocs(ctx, "users", func(doc []byte) error {
		var u User
		if err := json.Unmarshal(doc, &u); err != nil {
			return err
		}
		s.users[u.ID] = u
		return nil
	}); err != nil {
		return err
	}
	if err := s.loadDocs(ctx, "connections", func(doc []byte) error {
		var c Connection
		if err := json.Unmarshal(doc, &c); err != nil {
			return err
		}
		s.connections[c.ID] = c
		return nil
	}); err != nil {
		return err
	}
	return s.loadDocs(ctx, "accounts", func(doc []byte) error {
		var a Account
		if err := json.Unmarshal(doc, &a); err != nil {
			return err
		}
		s.accounts[a.ID] = a
		return nil
	})
}

// ---- projects and memberships ----

func (s *PostgresStore) AddMember(project, user ident.ID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ms, added, err := s.prepareAddMember(project, user)
	if err != nil || !added {
		return err
	}
	if err := s.registryTx("AddMember", func(ctx context.Context, tx pgx.Tx) error {
		return putMembershipTx(ctx, tx, ms)
	}); err != nil {
		return err
	}
	s.applyPutMembership(ms)
	return nil
}

func (s *PostgresStore) PutMembership(ms Membership) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ms, err := s.preparePutMembership(ms)
	if err != nil {
		return err
	}
	if err := s.registryTx("PutMembership", func(ctx context.Context, tx pgx.Tx) error {
		return putMembershipTx(ctx, tx, ms)
	}); err != nil {
		return err
	}
	s.applyPutMembership(ms)
	return nil
}

func putMembershipTx(ctx context.Context, tx pgx.Tx, ms Membership) error {
	delivery, err := json.Marshal(ms.Delivery)
	if err != nil {
		return err
	}
	if ms.Delivery == nil {
		delivery = []byte("[]")
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO memberships (project_id, user_id, delivery) VALUES ($1,$2,$3)
		 ON CONFLICT (project_id, user_id) DO UPDATE SET delivery = EXCLUDED.delivery`,
		ms.ProjectID, ms.UserID, delivery)
	return err
}

func (s *PostgresStore) RemoveMember(project, user ident.ID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareRemoveMember(project, user); err != nil {
		return err
	}
	if err := s.registryTx("RemoveMember", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM memberships WHERE project_id = $1 AND user_id = $2`, project, user)
		return err
	}); err != nil {
		return err
	}
	s.applyRemoveMember(project, user)
	return nil
}

// insertProjectTx inserts a new project row with its id (and the id's
// participants row).
func insertProjectTx(ctx context.Context, tx pgx.Tx, p Project) error {
	p.Roster.Humans = nil // the registry holds them (people.go)
	if err := insertParticipantTx(ctx, tx, p.ID); err != nil {
		return err
	}
	doc, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO projects (name, id, doc, status) VALUES ($1,$2,$3,$4)`, p.Name, p.ID, doc, projectStatus(p))
	return err
}

// putProjectRowTx updates an existing project's row (by id): its name, doc
// and status.
func putProjectRowTx(ctx context.Context, tx pgx.Tx, p Project) error {
	p.Roster.Humans = nil
	doc, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE projects SET name = $2, doc = $3, status = $4, version = version + 1, updated_at = now() WHERE id = $1`,
		p.ID, p.Name, doc, projectStatus(p))
	return err
}

// projectStatus is a project's status column value.
func projectStatus(p Project) string {
	if p.Status == "" {
		return string(StatusLive)
	}
	return string(p.Status)
}

// upsertProjectTx writes a project row by name, keeping its id column in step
// with the doc.
func upsertProjectTx(ctx context.Context, tx pgx.Tx, p Project) error {
	p.Roster.Humans = nil // the registry holds them (people.go)
	if err := insertParticipantTx(ctx, tx, p.ID); err != nil {
		return err
	}
	doc, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO projects (name, id, doc, status) VALUES ($1,$2,$3,$4)
		 ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, doc = EXCLUDED.doc, status = EXCLUDED.status, version = projects.version + 1, updated_at = now()`,
		p.Name, p.ID, doc, projectStatus(p))
	return err
}

// ensureProjectIDs gives every loaded project whose doc lacks an id one and
// persists it, so later loads see the same id. The row is locked and an id
// already in its column wins (a concurrent start backfilled it, or an older
// binary rewrote the doc without it), so every process converges on one id.
// It then loads the memberships, which reference those ids. load's project
// part; no lock.
func (s *PostgresStore) ensureProjectIDs(ctx context.Context) error {
	for name, p := range s.projects {
		if p.ID != "" {
			continue
		}
		if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			var have *string
			if err := tx.QueryRow(ctx, `SELECT id FROM projects WHERE name = $1 AND status = 'live' FOR UPDATE`, name).Scan(&have); err != nil {
				return err
			}
			if have != nil {
				p.ID = ident.ID(*have)
			} else {
				p.ID = newProject(name).ID
				if err := insertParticipantTx(ctx, tx, p.ID); err != nil {
					return err
				}
			}
			doc, err := json.Marshal(p)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE projects SET id = $1, doc = $2 WHERE name = $3 AND status = 'live'`, p.ID, doc, name)
			return err
		}); err != nil {
			return fmt.Errorf("pgstore: backfill project id for %q: %w", name, err)
		}
		s.projects[name] = p
	}
	rows, err := s.pool.Query(ctx, `SELECT project_id, user_id, delivery FROM memberships`)
	if err != nil {
		return fmt.Errorf("pgstore: load memberships: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var project, user string
		var delivery []byte
		if err := rows.Scan(&project, &user, &delivery); err != nil {
			return err
		}
		ms := Membership{ProjectID: ident.ID(project), UserID: ident.ID(user)}
		if err := json.Unmarshal(delivery, &ms.Delivery); err != nil {
			return fmt.Errorf("pgstore: decode membership delivery: %w", err)
		}
		if len(ms.Delivery) == 0 {
			ms.Delivery = nil
		}
		s.applyPutMembership(ms)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := s.loadLegacyAliases(ctx); err != nil {
		return err
	}
	if err := s.loadStandingSessions(ctx); err != nil {
		return err
	}
	if err := s.loadShareGrants(ctx); err != nil {
		return err
	}
	if err := s.loadPushSubscriptions(ctx); err != nil {
		return err
	}
	if err := s.loadAppTokens(ctx); err != nil {
		return err
	}
	if err := s.loadRailOrders(ctx); err != nil {
		return err
	}
	if err := s.loadUserPrefs(ctx); err != nil {
		return err
	}
	if err := s.loadAppScopes(ctx); err != nil {
		return err
	}
	if err := s.loadAddedCredentials(ctx); err != nil {
		return err
	}
	if err := s.loadSessionColors(ctx); err != nil {
		return err
	}
	if err := s.loadPluginRevs(ctx); err != nil {
		return err
	}
	if err := s.loadEndedSessions(ctx); err != nil {
		return err
	}
	if err := s.loadManagers(ctx); err != nil {
		return err
	}
	return s.loadChannels(ctx)
}

// loadLegacyAliases fills the frozen legacy_human_aliases map. load's part; no lock.
func (s *PostgresStore) loadLegacyAliases(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT project_name, human_name, user_id FROM legacy_human_aliases`)
	if err != nil {
		return fmt.Errorf("pgstore: load legacy_human_aliases: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var project, name, user string
		if err := rows.Scan(&project, &name, &user); err != nil {
			return err
		}
		if s.aliases[project] == nil {
			s.aliases[project] = map[string]ident.ID{}
		}
		s.aliases[project][name] = ident.ID(user)
	}
	return rows.Err()
}

func (s *PostgresStore) PutStandingSession(project ident.ID, role, name, sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.preparePutStandingSession(project, role, name, sessionID); err != nil {
		return err
	}
	if err := s.registryTx("PutStandingSession", func(ctx context.Context, tx pgx.Tx) error {
		return putStandingSessionTx(ctx, tx, project, role, name, sessionID, "")
	}); err != nil {
		return err
	}
	s.applyPutStandingSession(project, role, name, sessionID)
	return nil
}

func putStandingSessionTx(ctx context.Context, tx pgx.Tx, project ident.ID, role, name, sessionID, manager string) error {
	// A re-put keeps the existing pin unless the entry brings one (an import).
	_, err := tx.Exec(ctx,
		`INSERT INTO standing_sessions (project_id, role, name, session_id, manager) VALUES ($1,$2,$3,$4,$5)
		 ON CONFLICT (project_id, role, name) DO UPDATE SET session_id = EXCLUDED.session_id,
		   manager = CASE WHEN EXCLUDED.manager <> '' THEN EXCLUDED.manager ELSE standing_sessions.manager END`,
		project, role, name, sessionID, manager)
	return err
}

func (s *PostgresStore) SetStandingSessionManager(project ident.ID, role, name, manager string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.registryTx("SetStandingSessionManager", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE standing_sessions SET manager = $4 WHERE project_id = $1 AND role = $2 AND name = $3`, project, role, name, manager)
		return err
	}); err != nil {
		return err
	}
	s.applySetStandingSessionManager(project, role, name, manager)
	return nil
}

func (s *PostgresStore) RemoveStandingSession(project ident.ID, role, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.registryTx("RemoveStandingSession", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM standing_sessions WHERE project_id = $1 AND role = $2 AND name = $3`, project, role, name)
		return err
	}); err != nil {
		return err
	}
	s.applyRemoveStandingSession(project, role, name)
	return nil
}

// loadStandingSessions fills the standing-session map. load's part; no lock.
func (s *PostgresStore) loadStandingSessions(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT project_id, role, name, session_id, manager FROM standing_sessions`)
	if err != nil {
		return fmt.Errorf("pgstore: load standing_sessions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var project, role, name, id, manager string
		if err := rows.Scan(&project, &role, &name, &id, &manager); err != nil {
			return err
		}
		s.applyPutStandingSession(ident.ID(project), role, name, id)
		s.applySetStandingSessionManager(ident.ID(project), role, name, manager)
	}
	return rows.Err()
}

func (s *PostgresStore) PutShareGrant(g ShareGrant) error {
	doc, err := json.Marshal(g)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareShareGrant(g); err != nil {
		return err
	}
	if err := s.registryTx("PutShareGrant", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`INSERT INTO share_grants (session_id, user_id, doc, expires_at) VALUES ($1,$2,$3,$4)
			 ON CONFLICT (session_id, user_id) DO UPDATE SET doc = EXCLUDED.doc, expires_at = EXCLUDED.expires_at`,
			g.SessionID, g.UserID, doc, g.ExpiresAt)
		return err
	}); err != nil {
		return err
	}
	s.applyPutShareGrant(g)
	return nil
}

func (s *PostgresStore) RemoveShareGrant(sessionID string, user ident.ID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.registryTx("RemoveShareGrant", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM share_grants WHERE session_id = $1 AND user_id = $2`, sessionID, user)
		return err
	}); err != nil {
		return err
	}
	s.applyRemoveShareGrant(sessionID, user)
	return nil
}

func (s *PostgresStore) RemoveShareGrantIf(want ShareGrant) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.matchesGrant(want) {
		return false, nil
	}
	if err := s.registryTx("RemoveShareGrantIf", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM share_grants WHERE session_id = $1 AND user_id = $2`, want.SessionID, want.UserID)
		return err
	}); err != nil {
		return false, err
	}
	s.applyRemoveShareGrant(want.SessionID, want.UserID)
	return true, nil
}

func (s *PostgresStore) RemoveShareGrantsOf(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.registryTx("RemoveShareGrantsOf", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM share_grants WHERE session_id = $1`, sessionID)
		return err
	}); err != nil {
		return err
	}
	s.applyRemoveShareGrantsOf(sessionID)
	return nil
}

// loadShareGrants fills the share-grant map. load's part; no lock.
func (s *PostgresStore) loadShareGrants(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT doc FROM share_grants`)
	if err != nil {
		return fmt.Errorf("pgstore: load share_grants: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var doc []byte
		if err := rows.Scan(&doc); err != nil {
			return err
		}
		var g ShareGrant
		if err := json.Unmarshal(doc, &g); err != nil {
			return fmt.Errorf("pgstore: decode share_grant: %w", err)
		}
		s.applyPutShareGrant(g)
	}
	return rows.Err()
}

func (s *PostgresStore) PutPushSubscription(p PushSubscription) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, evicted, err := s.preparePushSubscription(p)
	if err != nil {
		return err
	}
	if err := s.registryTx("PutPushSubscription", func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO push_subscriptions (endpoint, user_id, p256dh, auth, user_agent, created_at, last_ok_at)
			 VALUES ($1,$2,$3,$4,$5,$6,$7)
			 ON CONFLICT (endpoint) DO UPDATE SET user_id = EXCLUDED.user_id, p256dh = EXCLUDED.p256dh,
			   auth = EXCLUDED.auth, user_agent = EXCLUDED.user_agent, created_at = EXCLUDED.created_at,
			   last_ok_at = EXCLUDED.last_ok_at`,
			p.Endpoint, p.UserID, p.P256dh, p.Auth, p.UserAgent, p.CreatedAt, p.LastOKAt); err != nil {
			return err
		}
		if len(evicted) > 0 {
			_, err := tx.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint = ANY($1)`, evicted)
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	s.applyPutPushSubscription(p, evicted)
	return nil
}

func (s *PostgresStore) DeletePushSubscription(endpoint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.registryTx("DeletePushSubscription", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint = $1`, endpoint)
		return err
	}); err != nil {
		return err
	}
	s.applyDeletePushSubscription(endpoint)
	return nil
}

func (s *PostgresStore) DeleteUserPushSubscription(user ident.ID, endpoint string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.pushSubs[endpoint]; !ok || p.UserID != user {
		return false, nil
	}
	if err := s.registryTx("DeleteUserPushSubscription", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint = $1 AND user_id = $2`, endpoint, user)
		return err
	}); err != nil {
		return false, err
	}
	s.applyDeletePushSubscription(endpoint)
	return true, nil
}

func (s *PostgresStore) TouchPushSubscription(endpoint string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pushSubs[endpoint]
	if !ok {
		return nil
	}
	if err := s.registryTx("TouchPushSubscription", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE push_subscriptions SET last_ok_at = $2 WHERE endpoint = $1`, endpoint, at)
		return err
	}); err != nil {
		return err
	}
	p.LastOKAt = at
	s.pushSubs[endpoint] = p
	return nil
}

// loadPushSubscriptions fills the push-subscription map. load's part; no lock.
func (s *PostgresStore) loadPushSubscriptions(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT endpoint, user_id, p256dh, auth, user_agent, created_at, last_ok_at FROM push_subscriptions`)
	if err != nil {
		return fmt.Errorf("pgstore: load push_subscriptions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var p PushSubscription
		if err := rows.Scan(&p.Endpoint, &p.UserID, &p.P256dh, &p.Auth, &p.UserAgent, &p.CreatedAt, &p.LastOKAt); err != nil {
			return err
		}
		p.CreatedAt, p.LastOKAt = p.CreatedAt.UTC(), p.LastOKAt.UTC()
		s.applyPutPushSubscription(p, nil)
	}
	return rows.Err()
}

func (s *PostgresStore) AddManager(r ManagerRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareAddManager(r); err != nil {
		return err
	}
	if err := s.registryTx("AddManager", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO managers (name, token_hash, created_at) VALUES ($1,$2,$3)`,
			r.Name, r.TokenHash, r.CreatedAt)
		return err
	}); err != nil {
		return err
	}
	s.applyPutManager(r)
	return nil
}

func (s *PostgresStore) SetManagerToken(name, tokenHash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.prepareSetManagerToken(name, tokenHash)
	if err != nil {
		return err
	}
	if err := s.registryTx("SetManagerToken", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE managers SET token_hash = $2 WHERE name = $1`, name, tokenHash)
		return err
	}); err != nil {
		return err
	}
	s.applyPutManager(r)
	return nil
}

func (s *PostgresStore) RemoveManager(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareRemoveManager(name); err != nil {
		return err
	}
	if err := s.registryTx("RemoveManager", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM managers WHERE name = $1`, name)
		return err
	}); err != nil {
		return err
	}
	s.applyRemoveManager(name)
	return nil
}

// loadManagers fills the manager registry. load's part; no lock.
func (s *PostgresStore) loadManagers(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT name, token_hash, created_at FROM managers`)
	if err != nil {
		return fmt.Errorf("pgstore: load managers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r ManagerRecord
		if err := rows.Scan(&r.Name, &r.TokenHash, &r.CreatedAt); err != nil {
			return err
		}
		r.CreatedAt = r.CreatedAt.UTC()
		s.applyPutManager(r)
	}
	return rows.Err()
}
