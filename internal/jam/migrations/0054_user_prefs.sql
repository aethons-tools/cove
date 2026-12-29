-- A person's saved preferences (the architecture book's member tabs page, The work tree):
-- one JSON value per user and name, such as the Work tab's tree grouping
-- (work-tree). Saving replaces it. Kept when the person is removed, like
-- their rail order.
CREATE TABLE user_prefs (
    user_id    text        NOT NULL,
    name       text        NOT NULL,
    value      jsonb       NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, name)
);
