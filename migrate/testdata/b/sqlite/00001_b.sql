-- +goose Up
CREATE TABLE b_t (id INTEGER PRIMARY KEY);

-- +goose Down
DROP TABLE b_t;
