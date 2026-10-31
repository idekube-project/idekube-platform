package repo

import "context"

type tx interface {
	Exec(ctx context.Context, sql string, args ...any) (int64, error)
}

type repository interface {
	Exec(ctx context.Context, t tx, scope any, sql string, args ...any) (int64, error)
}

const prose = "this is not SQL: it's about widgets, gadgets, and teams"

func scoped(ctx context.Context, r repository, t tx, scope any) error {
	if _, err := r.Exec(ctx, t, scope, "UPDATE widgets SET size = $1 WHERE {scope:team_id}", 1); err != nil {
		return err
	}
	_, err := r.Exec(ctx, t, scope, "SELECT w.id FROM widgets w JOIN gadgets g ON g.id = w.id "+
		"WHERE {scope:w.team_id}")
	return err
}

// Inserted rows carry their team_id as a value; the caller authorizes the target team.
func inserts(ctx context.Context, t tx, teamID string) error {
	for _, sql := range []string{
		"INSERT INTO widgets (id, team_id) VALUES ($1, $2)",
		"INSERT INTO widgets (id, team_id) VALUES ($1, $2) ON CONFLICT (id) DO UPDATE SET size = EXCLUDED.size",
		"INSERT INTO widgets_archive (id, team_id) SELECT id, $1 FROM settings",
		"WITH ins AS (INSERT INTO gadgets (id, team_id) VALUES ($1, $1) RETURNING id) SELECT id FROM ins",
	} {
		if _, err := t.Exec(ctx, sql, teamID); err != nil {
			return err
		}
	}
	return nil
}

func notTenant(ctx context.Context, t tx) error {
	for _, sql := range []string{
		"DELETE FROM settings WHERE id = $1",
		"SELECT team FROM scratch",
		"SELECT 'FROM widgets' FROM gizmos",
		"SELECT * FROM doomed",
		"SELECT * FROM renamed_from",
		"SELECT extract(epoch FROM now())",
		"SELECT x FROM unnest($1::text[]) AS u(x)",
	} {
		if _, err := t.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}
