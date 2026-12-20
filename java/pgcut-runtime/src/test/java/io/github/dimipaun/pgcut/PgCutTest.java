package io.github.dimipaun.pgcut;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.junit.jupiter.api.Assumptions.assumeFalse;

import java.io.IOException;
import java.net.URL;
import java.net.URLClassLoader;
import java.nio.file.Files;
import java.nio.file.Path;
import java.sql.Connection;
import java.sql.DriverManager;
import java.sql.ResultSet;
import java.sql.SQLException;
import java.sql.Statement;
import java.util.ArrayList;
import java.util.List;
import java.util.UUID;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

/**
 * Runs against a real PostgreSQL. PGCUT_TEST_JDBC_URL names a database the tests can create scratch databases
 * from, such as jdbc:postgresql://localhost/postgres?user=me. Without it these tests are skipped.
 */
class PgCutTest {
    private static final String ADMIN_URL = System.getenv("PGCUT_TEST_JDBC_URL");
    private static final Path BASIC = Path.of(System.getProperty("pgcut.testdata"), "runtime", "basic");

    private String db;
    private Connection conn;

    @BeforeEach
    void createDatabase() throws SQLException {
        assumeFalse(ADMIN_URL == null || ADMIN_URL.isEmpty(), "PGCUT_TEST_JDBC_URL is not set");
        db = "pgcut_test_" + UUID.randomUUID().toString().replace("-", "").substring(0, 12);
        try (Connection admin = DriverManager.getConnection(ADMIN_URL); Statement st = admin.createStatement()) {
            st.execute("CREATE DATABASE " + db);
        }
        conn = DriverManager.getConnection(ADMIN_URL.replaceFirst("/[^/?]*(\\?|$)", "/" + db + "$1"));
    }

    @AfterEach
    void dropDatabase() throws SQLException {
        if (conn != null) {
            conn.close();
            try (Connection admin = DriverManager.getConnection(ADMIN_URL);
                 Statement st = admin.createStatement()) {
                st.execute("DROP DATABASE IF EXISTS " + db + " WITH (FORCE)");
            }
        }
    }

    private void load(Path file) throws IOException, SQLException {
        try (Statement st = conn.createStatement()) {
            st.execute(Files.readString(file));
        }
    }

    private String query(String sql) throws SQLException {
        try (Statement st = conn.createStatement(); ResultSet rs = st.executeQuery(sql)) {
            return rs.next() ? rs.getString(1) : null;
        }
    }

    private String marker() throws SQLException {
        return query("SELECT string_agg(relname, ',') FROM pg_class WHERE relname LIKE 'SCHEMA\\_VERSION\\_\\_%'");
    }

    @Test
    void loadsTheRequiredSnapshotIntoAnEmptyDatabase() throws Exception {
        PgCut.Result r = PgCut.fromDirectory(BASIC).apply(conn);
        assertNull(r.before());
        assertEquals(Version.parse("1.0.3"), r.after());
        assertEquals("SCHEMA_VERSION__1_0_3", marker());
        assertNull(query("SELECT to_regclass('pgcut.after_commit')"));
    }

    @Test
    void upgradesInSegmentsAndRunsTheAfterCommitPart() throws Exception {
        load(BASIC.resolve("full/schema-1.0.0.pgsql.sql"));
        PgCut.Result r = PgCut.fromDirectory(BASIC).apply(conn);
        assertEquals(Version.parse("1.0.0"), r.before());
        assertEquals(Version.parse("1.0.3"), r.after());
        assertEquals("SCHEMA_VERSION__1_0_3", marker());
        // 1.0.2 -> 1.0.3 clusters on the index the previous diff built after commit
        assertEquals("t", query("SELECT indisvalid AND indisclustered FROM pg_index"
                + " WHERE indexrelid = 'idx_orders_created'::regclass"));
        assertEquals("1.0.1 -> 1.0.2", query("SELECT diff FROM pgcut.after_commit WHERE done_at IS NOT NULL"));
        assertTrue(conn.getAutoCommit());
    }

    @Test
    void resumesAPendingAfterCommitPartAndReplacesAnInvalidIndex() throws Exception {
        load(BASIC.resolve("full/schema-1.0.2.pgsql.sql"));
        // As if the process died while the concurrent build ran: the index is INVALID and the part is pending.
        try (Statement st = conn.createStatement()) {
            st.execute("UPDATE pg_index SET indisvalid = false WHERE indexrelid = 'idx_orders_created'::regclass");
            st.execute("CREATE SCHEMA pgcut; CREATE TABLE pgcut.after_commit (diff text PRIMARY KEY,"
                    + " statements text NOT NULL, recorded_at timestamptz NOT NULL DEFAULT now(), done_at timestamptz);"
                    + " INSERT INTO pgcut.after_commit (diff, statements) VALUES ('1.0.1 -> 1.0.2',"
                    + " 'CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_orders_created ON orders (created_at);')");
        }
        PgCut.fromDirectory(BASIC).apply(conn);
        assertEquals("t", query("SELECT indisvalid FROM pg_index WHERE indexrelid = 'idx_orders_created'::regclass"));
        assertEquals("0", query("SELECT count(*) FROM pgcut.after_commit WHERE done_at IS NULL"));
        assertEquals("SCHEMA_VERSION__1_0_3", marker());
    }

    @Test
    void serializesConcurrentStarts() throws Exception {
        load(BASIC.resolve("full/schema-1.0.0.pgsql.sql"));
        String url = ADMIN_URL.replaceFirst("/[^/?]*(\\?|$)", "/" + db + "$1");
        ExecutorService pool = Executors.newFixedThreadPool(4);
        try {
            List<Future<PgCut.Result>> runs = new ArrayList<>();
            for (int i = 0; i < 4; i++) {
                runs.add(pool.submit(() -> {
                    try (Connection c = DriverManager.getConnection(url)) {
                        return PgCut.fromDirectory(BASIC).apply(c);
                    }
                }));
            }
            int upgraded = 0;
            for (Future<PgCut.Result> run : runs) {
                PgCut.Result r = run.get(60, TimeUnit.SECONDS);
                assertEquals(Version.parse("1.0.3"), r.after());
                upgraded += r.changed() ? 1 : 0;
            }
            assertEquals(1, upgraded);
        } finally {
            pool.shutdownNow();
        }
        assertEquals("SCHEMA_VERSION__1_0_3", marker());
    }

    @Test
    void leavesANewerDatabaseAlone() throws Exception {
        try (Statement st = conn.createStatement()) {
            st.execute("CREATE TABLE \"SCHEMA_VERSION__2_0_0\" (id int)");
        }
        PgCut.Result r = PgCut.fromDirectory(BASIC).apply(conn);
        assertFalse(r.changed());
        assertEquals("SCHEMA_VERSION__2_0_0", marker());
    }

    @Test
    void rejectsADatabaseBelowTheOldestSnapshot() throws Exception {
        try (Statement st = conn.createStatement()) {
            st.execute("CREATE TABLE \"SCHEMA_VERSION__0_9_0\" (id int)");
        }
        IOException e = assertThrows(IOException.class, () -> PgCut.fromDirectory(BASIC).apply(conn));
        assertTrue(e.getMessage().contains("minimum supported 1.0.0"), e.getMessage());
    }

    @Test
    void rejectsAGapBeforeChangingAnything(@TempDir Path dir) throws Exception {
        copy(BASIC, dir);
        Files.delete(dir.resolve("diff/schema-diff-1.0.1-1.0.2.pgsql.sql"));
        load(BASIC.resolve("full/schema-1.0.0.pgsql.sql"));
        IOException e = assertThrows(IOException.class, () -> PgCut.fromDirectory(dir).apply(conn));
        assertTrue(e.getMessage().contains("gap at 1.0.1"), e.getMessage());
        assertEquals("SCHEMA_VERSION__1_0_0", marker());
    }

    @Test
    void rollsBackAFailingSegment(@TempDir Path dir) throws Exception {
        copy(BASIC, dir);
        Files.writeString(dir.resolve("diff/schema-diff-1.0.0-1.0.1.pgsql.sql"),
                "DROP TABLE \"SCHEMA_VERSION__1_0_0\";\nCREATE TABLE \"SCHEMA_VERSION__1_0_1\" (id int);\n"
                        + "ALTER TABLE orders ADD COLUMN note text;\nALTER TABLE nope ADD COLUMN x int;\n");
        load(BASIC.resolve("full/schema-1.0.0.pgsql.sql"));
        assertThrows(SQLException.class, () -> PgCut.fromDirectory(dir).apply(conn));
        assertEquals("SCHEMA_VERSION__1_0_0", marker());
        assertNull(query("SELECT attname FROM pg_attribute WHERE attrelid = 'orders'::regclass AND attname = 'note'"));
        assertTrue(conn.getAutoCommit());
    }

    @Test
    void readsTheSchemaFromTheClasspath() throws Exception {
        try (var cl = new URLClassLoader(new URL[] {BASIC.getParent().toUri().toURL()}, null)) {
            assertEquals(Version.parse("1.0.3"), PgCut.fromClasspath(cl, "basic").requiredVersion());
        }
    }

    private static void copy(Path from, Path to) throws IOException {
        try (var s = Files.walk(from)) {
            for (Path p : s.toList()) {
                Path t = to.resolve(from.relativize(p).toString());
                if (Files.isDirectory(p)) {
                    Files.createDirectories(t);
                } else {
                    Files.copy(p, t);
                }
            }
        }
    }
}
