package io.github.dimipaun.pgcut;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Comparator;
import java.util.List;
import java.util.TreeMap;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import java.util.stream.Stream;

/** A schema directory: schema.pgsql.sql, full/ and diff/ (FORMAT.md, section 2). */
final class Repo {
    static final String SCHEMA_FILE = "schema.pgsql.sql";
    static final String AFTER_COMMIT_MARKER = "-- pgcut:after-commit";

    private static final Pattern FULL_NAME = Pattern.compile("schema-(" + Version.PATTERN + ")\\.pgsql\\.sql");
    private static final Pattern DIFF_NAME =
            Pattern.compile("schema-diff-(" + Version.PATTERN + ")-(" + Version.PATTERN + ")\\.pgsql\\.sql");
    private static final Pattern CREATE_MARKER = Pattern.compile(
            "(?i)create\\s+table\\s+(?:\"?public\"?\\.)?\"" + Version.MARKER_PREFIX + "(" + Version.PATTERN + ")\"");

    record Diff(Version from, Version to, Path path) {
        @Override
        public String toString() {
            return from + " -> " + to;
        }
    }

    /** A diff's text, cut at the after-commit marker. {@code afterCommit} is empty when there is none. */
    record Sections(String main, String afterCommit) {
    }

    final Path dir;
    final Version required;
    final TreeMap<Version, Path> fulls = new TreeMap<>();
    final List<Diff> diffs = new ArrayList<>();

    Repo(Path dir) throws IOException {
        this.dir = dir;
        Path schema = dir.resolve(SCHEMA_FILE);
        Matcher m = CREATE_MARKER.matcher(read(schema));
        if (!m.find()) {
            throw new IOException(schema + " creates no " + Version.MARKER_PREFIX + " marker table");
        }
        required = Version.parse(m.group(1));
        for (Path p : list(dir.resolve("full"))) {
            Matcher f = FULL_NAME.matcher(p.getFileName().toString());
            if (f.matches()) {
                fulls.put(Version.parse(f.group(1)), p);
            }
        }
        for (Path p : list(dir.resolve("diff"))) {
            Matcher d = DIFF_NAME.matcher(p.getFileName().toString());
            if (d.matches()) {
                diffs.add(new Diff(Version.parse(d.group(1)), Version.parse(d.group(3)), p));
            }
        }
        diffs.sort(Comparator.comparing(Diff::from).thenComparing(Diff::to));
    }

    private static List<Path> list(Path dir) throws IOException {
        if (!Files.isDirectory(dir)) {
            return List.of();
        }
        try (Stream<Path> s = Files.list(dir)) {
            return s.filter(Files::isRegularFile).toList();
        }
    }

    static String read(Path p) throws IOException {
        return new String(Files.readAllBytes(p), StandardCharsets.UTF_8);
    }

    /** The diffs that take {@code from} to exactly {@code to} (FORMAT.md, section 4). */
    List<Diff> chain(Version from, Version to) throws IOException {
        List<Diff> out = new ArrayList<>();
        Version at = from;
        for (Diff d : diffs) {
            if (d.from.compareTo(from) < 0 || d.to.compareTo(to) > 0) {
                continue;
            }
            if (!d.from.equals(at)) {
                throw new IOException("no diff chain from " + from + " to " + to + ": gap at " + at
                        + " (next diff starts at " + d.from + ")");
            }
            out.add(d);
            at = d.to;
        }
        if (!at.equals(to)) {
            throw new IOException("no diff chain from " + from + " to " + to + ": it ends at " + at);
        }
        return out;
    }

    static Sections sections(String sql, Path source) throws IOException {
        String[] lines = sql.split("\n", -1);
        int at = -1;
        for (int i = 0; i < lines.length; i++) {
            if (lines[i].stripTrailing().equals(AFTER_COMMIT_MARKER)) {
                if (at >= 0) {
                    throw new IOException(source + ": more than one " + AFTER_COMMIT_MARKER + " line");
                }
                at = i;
            }
        }
        if (at < 0) {
            return new Sections(sql, "");
        }
        return new Sections(String.join("\n", List.of(lines).subList(0, at)),
                String.join("\n", List.of(lines).subList(at + 1, lines.length)));
    }
}
