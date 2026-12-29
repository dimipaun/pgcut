DROP TABLE "SCHEMA_VERSION__1_0_1";
CREATE TABLE "SCHEMA_VERSION__1_0_2" (id int);

-- fails, and must take the 1.0.0 -> 1.0.1 diff down with it
ALTER TABLE nope ADD COLUMN x int;
