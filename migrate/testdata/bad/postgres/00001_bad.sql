-- +goose Up
CREATE TABLE bad_t (id INTEGER PRIMARY KEY, nope NOT_A_REAL_SYNTAX ((;

-- +goose Down
DROP TABLE bad_t;
