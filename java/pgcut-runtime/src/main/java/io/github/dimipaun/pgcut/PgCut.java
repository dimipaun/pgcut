package io.github.dimipaun.pgcut;

import java.io.IOException;
import java.lang.System.Logger;
import java.lang.System.Logger.Level;
import java.net.URI;
import java.net.URISyntaxException;
import java.net.URL;
import java.nio.file.FileSystemAlreadyExistsException;
import java.nio.file.FileSystems;
import java.nio.file.Path;
import java.sql.Connection;
import java.sql.PreparedStatement;
import java.sql.ResultSet;
import java.sql.SQLException;
import java.sql.Statement;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Map.Entry;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * Brings a PostgreSQL database to the schema version its application requires, as FORMAT.md, sections 5 and
 * 6, describe. Typical use, at application startup:
 *
 * <pre>{@code
 * try (Connection conn = dataSource.getConnection()) {
 *     PgCut.fromClasspath("db").apply(conn);
 * }
 * }</pre>
 */
public final class PgCut {
    /** The advisory lock every pgcut runtime and the CLI take, so they exclude each other. */
    public static final long LOCK_KEY = 423746393673L;

    private static final Logger log = System.getLogger(PgCut.class.getName());
    private static final Pattern CONCURRENT_INDEX = Pattern.compile(
            "(?is)^create\\s+(?:unique\\s+)?index\\s+concurrently\\s+(?:if\\s+not\\s+exists\\s+)?"
                    + "((?:\"[^\"]+\"|[\\w$]+)(?:\\.(?:\"[^\"]+\"|[\\w$]+))?)\\s+on\\b");

    /** What {@link #apply} did. {@code before} is null for a database that was empty. */
    public record Result(Version before, Version after) {
        public boolean changed() {
            return before == null || !before.equals(after);
        }
    }

    private final Repo repo;

    private PgCut(Repo repo) {
        this.repo = repo;
    }

    /** A schema directory on the file system: the one holding schema.pgsql.sql, full/ and diff/. */
    public static PgCut fromDirectory(Path dir) throws IOException {
        return new PgCut(new Repo(dir));
    }

    /** A schema directory on the classpath, such as {@code "db"} for {@code src/main/resources/db}. */
    public static PgCut fromClasspath(String dir) throws IOException {
        ClassLoader cl = Thread.currentThread().getContextClassLoader();
        if (cl == null) {
            cl = PgCut.class.getClassLoader();
        }
        return fromClasspath(cl, dir);
    }

    public static PgCut fromClasspath(ClassLoader cl, String dir) throws IOException {
        String base = dir.replaceAll("^/+|/+$", "");
        URL url = cl.getResource(base + "/" + Repo.SCHEMA_FILE);
        if (url == null) {
            throw new IOException("no " + base + "/" + Repo.SCHEMA_FILE + " on the classpath");
        }
        try {
            URI uri = url.toURI();
            if ("file".equals(uri.getScheme())) {
                return fromDirectory(Path.of(uri).getParent());
            }
            // shortcut: a schema inside a jar is read through the JDK's zip file system, which does not open
            // Spring Boot's nested jars; extract the directory, or use fromDirectory, until someone needs that.
            try {
                FileSystems.newFileSystem(uri, Map.of());
            } catch (FileSystemAlreadyExistsException ignored) {
                // another caller opened it
            }
            return fromDirectory(Path.of(uri).getParent());
        } catch (URISyntaxException e) {
            throw new IOException("bad classpath URL " + url, e);
        }
    }

    /** The version the application requires, declared by schema.pgsql.sql. */
    public Version requiredVersion() {
        return repo.required;
    }

    /**
     * Brings the database to {@link #requiredVersion()}. Holds the pgcut advisory lock throughout. The
     * connection's auto-commit setting is restored before returning.
     *
     * @throws SQLException if a statement fails; the failing segment is rolled back
     * @throws IOException if the schema directory cannot take the database to the required version
     */
    public Result apply(Connection conn) throws SQLException, IOException {
        boolean autoCommit = conn.getAutoCommit();
        conn.setAutoCommit(true);
        lock(conn);
        try {
            return applyLocked(conn);
        } finally {
            try (PreparedStatement unlock = conn.prepareStatement("SELECT pg_advisory_unlock(?)")) {
                unlock.setLong(1, LOCK_KEY);
                unlock.execute();
            } catch (SQLException e) {
                log.log(Level.WARNING, "could not release the pgcut advisory lock", e);
            }
            conn.setAutoCommit(autoCommit);
        }
    }

    /**
     * Polls for the lock instead of blocking in pg_advisory_lock: a blocked call is an open transaction, and the
     * holder's CREATE INDEX CONCURRENTLY waits for every open transaction to end, so the two would deadlock.
     */
    private static void lock(Connection conn) throws SQLException {
        long sleep = 50;
        boolean logged = false;
        while (true) {
            try (PreparedStatement ps = conn.prepareStatement("SELECT pg_try_advisory_lock(?)")) {
                ps.setLong(1, LOCK_KEY);
                try (ResultSet rs = ps.executeQuery()) {
                    rs.next();
                    if (rs.getBoolean(1)) {
                        return;
                    }
                }
            }
            if (!logged) {
                log.log(Level.INFO, "waiting for another process to finish its schema upgrade");
                logged = true;
            }
            try {
                Thread.sleep(sleep);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                throw new SQLException("interrupted while waiting for the pgcut lock", e);
            }
            sleep = Math.min(sleep * 2, 1000);
        }
    }

    private Result applyLocked(Connection conn) throws SQLException, IOException {
        Version required = repo.required;
        runPendingAfterCommit(conn);

        Version current = currentVersion(conn);
        Version before = current;
        if (current == null) {
            if (hasTables(conn)) {
                throw new IOException("the database has tables but no " + Version.MARKER_PREFIX + " marker table");
            }
            Entry<Version, Path> full = repo.fulls.floorEntry(required);
            current = full == null ? Version.INIT : full.getKey();
            // Check the rest of the way first: a snapshot loaded without its diffs would leave the database stuck.
            readSections(repo.chain(current, required));
            log.log(Level.INFO, "empty database: loading the {0} schema", current);
            String sql = full == null ? "CREATE TABLE \"" + Version.INIT.markerTable() + "\" (id int);"
                    : Repo.read(full.getValue());
            inTransaction(conn, () -> execute(conn, sql));
        }

        int cmp = current.compareTo(required);
        if (cmp == 0) {
            log.log(Level.INFO, "schema is at {0}", current);
            return new Result(before, current);
        }
        if (cmp > 0) {
            log.log(Level.ERROR, "the database schema {0} is newer than the {1} this application requires;"
                    + " leaving it unchanged", current, required);
            return new Result(before, current);
        }
        if (!repo.fulls.isEmpty() && current.compareTo(repo.fulls.firstKey()) < 0) {
            throw new IOException("the database schema " + current + " is older than the minimum supported "
                    + repo.fulls.firstKey());
        }

        // Read and check everything before changing anything.
        List<Repo.Diff> chain = repo.chain(current, required);
        List<Repo.Sections> sections = readSections(chain);

        log.log(Level.INFO, "upgrading the schema from {0} to {1} ({2} diffs)", current, required, chain.size());
        int start = 0;
        for (int i = 0; i < chain.size(); i++) {
            Repo.Sections s = sections.get(i);
            if (s.afterCommit().isBlank() && i < chain.size() - 1) {
                continue;
            }
            List<Repo.Diff> segment = chain.subList(start, i + 1);
            List<Repo.Sections> parts = sections.subList(start, i + 1);
            Repo.Diff last = segment.get(segment.size() - 1);
            inTransaction(conn, () -> {
                for (int k = 0; k < segment.size(); k++) {
                    log.log(Level.INFO, "applying {0}", segment.get(k));
                    execute(conn, parts.get(k).main());
                }
                if (!s.afterCommit().isBlank()) {
                    recordPending(conn, last.toString(), s.afterCommit());
                }
            });
            if (!s.afterCommit().isBlank()) {
                runAfterCommit(conn, last.toString(), s.afterCommit());
            }
            start = i + 1;
        }
        log.log(Level.INFO, "schema is at {0}", required);
        return new Result(before, required);
    }

    private static List<Repo.Sections> readSections(List<Repo.Diff> chain) throws IOException {
        List<Repo.Sections> sections = new ArrayList<>();
        for (Repo.Diff d : chain) {
            sections.add(Repo.sections(Repo.read(d.path()), d.path()));
        }
        return sections;
    }

    private interface SqlWork {
        void run() throws SQLException;
    }

    private static void inTransaction(Connection conn, SqlWork work) throws SQLException {
        conn.setAutoCommit(false);
        try {
            work.run();
            conn.commit();
        } catch (SQLException | RuntimeException e) {
            try {
                conn.rollback();
            } catch (SQLException re) {
                e.addSuppressed(re);
            }
            throw e;
        } finally {
            conn.setAutoCommit(true);
        }
    }

    private static void execute(Connection conn, String sql) throws SQLException {
        try (Statement st = conn.createStatement()) {
            st.execute(sql);
        }
    }

    private static Version currentVersion(Connection conn) throws SQLException {
        List<String> markers = new ArrayList<>();
        try (Statement st = conn.createStatement();
             ResultSet rs = st.executeQuery("SELECT c.relname FROM pg_class c"
                     + " WHERE c.relkind IN ('r', 'p') AND pg_table_is_visible(c.oid)"
                     + " AND c.relname LIKE '" + Version.MARKER_PREFIX.replace("_", "\\_") + "%'")) {
            while (rs.next()) {
                markers.add(rs.getString(1));
            }
        }
        if (markers.size() > 1) {
            throw new SQLException("the database has more than one schema version marker: " + markers);
        }
        return markers.isEmpty() ? null : Version.parse(markers.get(0).substring(Version.MARKER_PREFIX.length()));
    }

    private static boolean hasTables(Connection conn) throws SQLException {
        try (Statement st = conn.createStatement();
             ResultSet rs = st.executeQuery("SELECT EXISTS (SELECT 1 FROM pg_class c"
                     + " WHERE c.relkind IN ('r', 'p') AND pg_table_is_visible(c.oid)"
                     + " AND c.relnamespace <> 'pg_catalog'::regnamespace)")) {
            rs.next();
            return rs.getBoolean(1);
        }
    }

    private static void recordPending(Connection conn, String diff, String sql) throws SQLException {
        execute(conn, "CREATE SCHEMA IF NOT EXISTS pgcut;"
                + " CREATE TABLE IF NOT EXISTS pgcut.after_commit (diff text PRIMARY KEY, statements text NOT NULL,"
                + " recorded_at timestamptz NOT NULL DEFAULT now(), done_at timestamptz)");
        try (PreparedStatement ps = conn.prepareStatement("INSERT INTO pgcut.after_commit (diff, statements)"
                + " VALUES (?, ?) ON CONFLICT (diff) DO UPDATE SET statements = EXCLUDED.statements, done_at = NULL")) {
            ps.setString(1, diff);
            ps.setString(2, sql);
            ps.executeUpdate();
        }
    }

    private static void runPendingAfterCommit(Connection conn) throws SQLException {
        try (Statement st = conn.createStatement();
             ResultSet rs = st.executeQuery("SELECT to_regclass('pgcut.after_commit') IS NOT NULL")) {
            rs.next();
            if (!rs.getBoolean(1)) {
                return;
            }
        }
        List<String[]> pending = new ArrayList<>();
        try (Statement st = conn.createStatement();
             ResultSet rs = st.executeQuery("SELECT diff, statements FROM pgcut.after_commit"
                     + " WHERE done_at IS NULL ORDER BY recorded_at, diff")) {
            while (rs.next()) {
                pending.add(new String[] {rs.getString(1), rs.getString(2)});
            }
        }
        for (String[] p : pending) {
            log.log(Level.WARNING, "resuming the after-commit part of {0}", p[0]);
            runAfterCommit(conn, p[0], p[1]);
        }
    }

    /** Runs each statement on its own with auto-commit on, then marks the diff's after-commit part done. */
    private static void runAfterCommit(Connection conn, String diff, String sql) throws SQLException {
        for (String stmt : SqlSplitter.split(sql)) {
            Matcher m = CONCURRENT_INDEX.matcher(stmt);
            if (m.find()) {
                dropInvalidIndex(conn, m.group(1));
            }
            log.log(Level.INFO, "after commit of {0}: {1}", diff, firstLine(stmt));
            execute(conn, stmt);
        }
        try (PreparedStatement ps = conn.prepareStatement(
                "UPDATE pgcut.after_commit SET done_at = now() WHERE diff = ?")) {
            ps.setString(1, diff);
            ps.executeUpdate();
        }
    }

    /**
     * A failed concurrent build leaves an INVALID index, which IF NOT EXISTS would then skip.
     * shortcut: an unqualified name is resolved through search_path, not the table's schema; qualify the index
     * name in the diff when the table is outside search_path.
     */
    private static void dropInvalidIndex(Connection conn, String name) throws SQLException {
        try (PreparedStatement ps = conn.prepareStatement(
                "SELECT NOT i.indisvalid FROM pg_index i WHERE i.indexrelid = to_regclass(?)")) {
            ps.setString(1, name);
            try (ResultSet rs = ps.executeQuery()) {
                if (!rs.next() || !rs.getBoolean(1)) {
                    return;
                }
            }
        }
        log.log(Level.WARNING, "dropping the invalid index {0} left by an earlier failed build", name);
        execute(conn, "DROP INDEX CONCURRENTLY IF EXISTS " + name);
    }

    private static String firstLine(String s) {
        int i = s.indexOf('\n');
        return i < 0 ? s : s.substring(0, i) + " ...";
    }
}
