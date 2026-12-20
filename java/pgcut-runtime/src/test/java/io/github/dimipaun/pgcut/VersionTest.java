package io.github.dimipaun.pgcut;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import org.junit.jupiter.api.Test;

class VersionTest {
    @Test
    void comparesNumerically() {
        assertTrue(Version.parse("0.0.10").compareTo(Version.parse("0.0.9")) > 0);
        assertEquals(Version.parse("1.2"), Version.parse("1.2.0"));
        assertEquals(Version.parse("1.2").hashCode(), Version.parse("1_2_0").hashCode());
    }

    @Test
    void namesTheMarker() {
        assertEquals("SCHEMA_VERSION__0_0_681", Version.parse("0.0.681").markerTable());
        assertEquals("0.0.681", Version.parse("0_0_681").toString());
    }

    @Test
    void rejectsJunk() {
        assertThrows(IllegalArgumentException.class, () -> Version.parse("1"));
        assertThrows(IllegalArgumentException.class, () -> Version.parse("1.2.3.4"));
        assertThrows(IllegalArgumentException.class, () -> Version.parse("v1.2"));
    }
}
