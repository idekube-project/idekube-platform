package bypass

import "context"

type tx interface {
	Exec(ctx context.Context, sql string, args ...any) (int64, error)
}

func direct(ctx context.Context, t tx, teamID, cond string) {
	_, _ = t.Exec(ctx, "SELECT id FROM widgets WHERE team_id = $1", teamID)
	_, _ = t.Exec(ctx, "SELECT id "+"FROM widgets")
	_, _ = t.Exec(ctx, `UPDATE "Sprockets" SET id = $1`, teamID)
	_, _ = t.Exec(ctx, "INSERT INTO public.gadgets (id) SELECT id FROM gadgets WHERE id = $1", teamID)
	_, _ = t.Exec(ctx, "SELECT s.id FROM settings s, widgets_archive w")
	_, _ = t.Exec(ctx, "DELETE FROM widgets_2026 -- {scope:team_id}")
	_, _ = t.Exec(ctx, "SELECT * FROM renamed_to JOIN gadgets g ON true")
	_, _ = t.Exec(ctx, "select id from widgets where "+cond)
}
