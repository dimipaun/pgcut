package io.github.dimipaun.pgcut;

import static org.junit.jupiter.api.Assertions.assertEquals;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import java.util.stream.Stream;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.MethodSource;

/** Runs the splitter cases shared with the other runtimes (testdata/split). */
class SqlSplitterTest {
    static Stream<Path> fixtures() throws IOException {
        Path dir = Path.of(System.getProperty("pgcut.testdata"), "split");
        List<Path> inputs;
        try (Stream<Path> s = Files.list(dir)) {
            inputs = s.filter(p -> p.toString().endsWith(".sql")).sorted().toList();
        }
        if (inputs.isEmpty()) {
            throw new IOException("no fixtures in " + dir);
        }
        return inputs.stream();
    }

    @ParameterizedTest
    @MethodSource("fixtures")
    void matchesFixture(Path input) throws IOException {
        String sql = Files.readString(input);
        String out = Files.readString(Path.of(input.toString().replaceAll("\\.sql$", ".out")));
        List<String> want = new ArrayList<>();
        for (String s : out.split("\n-- pgcut:next\n", -1)) {
            if (!s.strip().isEmpty()) {
                want.add(s.strip());
            }
        }
        assertEquals(want, SqlSplitter.split(sql));
    }
}
