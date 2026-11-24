-- Maintain each team's credit balance atomically on teams and index the
-- common lookups of deleting teams and ledger queries.

-- +goose Up
ALTER TABLE teams ADD COLUMN balance_millis bigint DEFAULT 0 NOT NULL;

-- +goose StatementBegin
CREATE FUNCTION maintain_team_balance() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.amount <> 0 THEN
            UPDATE teams SET balance_millis = balance_millis + NEW.amount WHERE id = NEW.team_id;
        END IF;
    ELSIF TG_OP = 'DELETE' THEN
        IF OLD.amount <> 0 THEN
            UPDATE teams SET balance_millis = balance_millis - OLD.amount WHERE id = OLD.team_id;
        END IF;
    ELSIF TG_OP = 'UPDATE' THEN
        IF NEW.team_id = OLD.team_id THEN
            IF NEW.amount <> OLD.amount THEN
                UPDATE teams SET balance_millis = balance_millis + (NEW.amount - OLD.amount) WHERE id = NEW.team_id;
            END IF;
        ELSE
            IF OLD.team_id < NEW.team_id THEN
                UPDATE teams SET balance_millis = balance_millis - OLD.amount WHERE id = OLD.team_id;
                UPDATE teams SET balance_millis = balance_millis + NEW.amount WHERE id = NEW.team_id;
            ELSE
                UPDATE teams SET balance_millis = balance_millis + NEW.amount WHERE id = NEW.team_id;
                UPDATE teams SET balance_millis = balance_millis - OLD.amount WHERE id = OLD.team_id;
            END IF;
        END IF;
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER maintain_team_balance
    AFTER INSERT OR UPDATE OF amount, team_id OR DELETE ON credit_ledger
    FOR EACH ROW EXECUTE FUNCTION maintain_team_balance();

UPDATE teams t
SET balance_millis = s.total
FROM (SELECT team_id, sum(amount)::bigint AS total FROM credit_ledger GROUP BY team_id) s
WHERE t.id = s.team_id AND t.balance_millis <> s.total;

CREATE INDEX ix_teams_deleting ON teams (id) WHERE status = 'deleting';
CREATE INDEX ix_credit_ledger_team_kind_at ON credit_ledger (team_id, kind, at DESC);

-- +goose Down
DROP INDEX ix_credit_ledger_team_kind_at;
DROP INDEX ix_teams_deleting;
DROP TRIGGER maintain_team_balance ON credit_ledger;
DROP FUNCTION maintain_team_balance();
ALTER TABLE teams DROP COLUMN balance_millis;
