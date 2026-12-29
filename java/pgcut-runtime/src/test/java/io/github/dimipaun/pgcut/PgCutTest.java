package io.github.dimipaun.pgcut;

import static org.junit.jupiter.api.Assertions.assertEquals;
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
import java.util.Properties;
import java.util.UUID;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.MethodSource;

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

    static List<Path> cases() throws IOException {
        try (var s = Files.list(BASIC.resolveSibling("cases"))) {
            return s.filter(Files::isDirectory).sorted().toList();
        }
    }

    /** The scenarios shared with the other runtimes (testdata/runtime/README.md). */
    @ParameterizedTest
    @MethodSource
    void cases(Path dir) throws Exception {
        Properties want = new Properties();
        try (var in = Files.newBufferedReader(dir.resolve("expected.properties"))) {
            want.load(in);
        }
        if (Files.exists(dir.resolve("before.sql"))) {
            load(dir.resolve("before.sql"));
        }
        PgCut pgcut = PgCut.fromDirectory(Files.exists(dir.resolve("schema")) ? dir.resolve("schema") : BASIC);
        String error = want.getProperty("error");
        if (error != null) {
            Exception e = assertThrows(Exception.class, () -> pgcut.apply(conn));
            assertTrue(e.getMessage().contains(error), e.getMessage());
        } else {
            PgCut.Result r = pgcut.apply(conn);
            assertEquals(want.getProperty("before"), r.before() == null ? null : r.before().toString());
            assertEquals(want.getProperty("after"), r.after().toString());
        }
        assertTrue(conn.getAutoCommit());
        String marker = want.getProperty("marker");
        assertEquals(marker == null ? null : Version.parse(marker).markerTable(), marker());
        if (Files.exists(dir.resolve("check.sql"))) {
            assertEquals("t", query(Files.readString(dir.resolve("check.sql"))));
        }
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
    void readsTheSchemaFromTheClasspath() throws Exception {
        try (var cl = new URLClassLoader(new URL[] {BASIC.getParent().toUri().toURL()}, null)) {
            assertEquals(Version.parse("1.0.3"), PgCut.fromClasspath(cl, "basic").requiredVersion());
        }
    }
}
