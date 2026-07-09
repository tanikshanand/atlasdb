-- demo_setup.sql
-- Bootstraps database, schemas, tables, indexes, and audits integrity

CREATE DATABASE testdb;
USE testdb;

CREATE TABLE users (
  id INTEGER PRIMARY KEY,
  name VARCHAR(50) NOT NULL,
  age INTEGER
);

INSERT INTO users (id, name, age) VALUES (1, 'Alice', 30);
INSERT INTO users (id, name, age) VALUES (2, 'Bob', 22);
INSERT INTO users (id, name, age) VALUES (3, 'Charlie', 35);

CREATE INDEX idx_age ON users(age);

-- Exposes cost-aware IndexScan planning
EXPLAIN SELECT name FROM users WHERE age > 26;

SELECT * FROM users WHERE age > 26;

-- Operational integrity diagnostics
VERIFY DATABASE;
CHECKSUM DATABASE;
