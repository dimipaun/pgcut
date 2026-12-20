INSERT INTO t VALUES ('a;b', 'it''s; fine', E'back\'slash;', "semi;colon");
-- a comment; with a semicolon
SELECT 1 /* block; /* nested; */ still comment; */ + 2;
