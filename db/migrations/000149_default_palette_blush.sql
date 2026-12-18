-- +goose Up

-- IMM-3488: Blush is the default palette for everyone. The column default moves
-- from 'zinc' to 'blush' (new rows, and the COALESCE in PatchUserSettings, which
-- changes with it), and every row that holds 'zinc' moves to 'blush'.
--
-- A stored 'zinc' cannot be told apart from never having chosen: 000106 made it
-- the default, and a person who picked Zinc on purpose wrote the same value as
-- one who never opened the picker. So everyone on 'zinc' moves, and a person
-- who wants Zinc chooses it again. Rows holding any other palette are left
-- alone. Running it twice changes nothing the second time.
ALTER TABLE user_settings ALTER COLUMN palette SET DEFAULT 'blush';

UPDATE user_settings SET palette = 'blush' WHERE palette = 'zinc';

-- +goose Down

-- Only the default goes back. The rows moved above cannot be moved back: after
-- the Up a 'blush' row might be one that was moved or one chosen, and the two
-- cannot be told apart, so they stay on Blush.
ALTER TABLE user_settings ALTER COLUMN palette SET DEFAULT 'zinc';
