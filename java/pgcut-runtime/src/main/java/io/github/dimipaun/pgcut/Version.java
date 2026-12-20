package io.github.dimipaun.pgcut;

import java.util.Arrays;
import java.util.regex.Pattern;

/**
 * A schema version: two or three non-negative integers, written with {@code .} or {@code _} separators.
 * A missing component counts as 0, so {@code 1.2} equals {@code 1.2.0}.
 */
public final class Version implements Comparable<Version> {
    /** Matches a version as it appears in file and table names. */
    public static final String PATTERN = "[0-9]{1,3}([._][0-9]{1,5}){1,2}";
    /** Starts the name of the table that records a database's schema version. */
    public static final String MARKER_PREFIX = "SCHEMA_VERSION__";

    private static final Pattern EXACT = Pattern.compile(PATTERN);

    /** The version of a database that holds only the version marker. */
    public static final Version INIT = parse("0.0.0");

    private final int[] parts;

    private Version(int[] parts) {
        this.parts = parts;
    }

    /** @throws IllegalArgumentException if {@code s} is not a version */
    public static Version parse(String s) {
        if (s == null || !EXACT.matcher(s).matches()) {
            throw new IllegalArgumentException("invalid version: " + s);
        }
        return new Version(Arrays.stream(s.split("[._]")).mapToInt(Integer::parseInt).toArray());
    }

    private int part(int i) {
        return i < parts.length ? parts[i] : 0;
    }

    @Override
    public int compareTo(Version o) {
        for (int i = 0; i < Math.max(parts.length, o.parts.length); i++) {
            int c = Integer.compare(part(i), o.part(i));
            if (c != 0) {
                return c;
            }
        }
        return 0;
    }

    @Override
    public boolean equals(Object o) {
        return o instanceof Version v && compareTo(v) == 0;
    }

    @Override
    public int hashCode() {
        return Arrays.hashCode(new int[] {part(0), part(1), part(2)});
    }

    private String join(String sep) {
        StringBuilder b = new StringBuilder();
        for (int i = 0; i < parts.length; i++) {
            b.append(i == 0 ? "" : sep).append(parts[i]);
        }
        return b.toString();
    }

    @Override
    public String toString() {
        return join(".");
    }

    /** The table name that records this version in a database. */
    public String markerTable() {
        return MARKER_PREFIX + join("_");
    }
}
