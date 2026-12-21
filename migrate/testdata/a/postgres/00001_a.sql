-- +goose Up
CREATE TABLE a_t (id INTEGER PRIMARY KEY);

-- +goose Down
DROP TABLE a_t;
